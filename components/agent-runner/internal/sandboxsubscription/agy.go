package sandboxsubscription

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/terminalbroker"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const (
	agyBinary      = "/usr/local/bin/agy"
	agyBrowserPath = "/opt/fusion/browser/agy-auth-capture.sh"
	agyLoginLimit  = 8 * time.Minute
	agyStopLimit   = 5 * time.Second
	agyURLLimit    = 4096
)

var errAGYProfile = errors.New("AGY profile unavailable")

type agyCommand func(context.Context) *exec.Cmd

// AGY 管理个人云端沙箱内官方 agy CLI 的隔离配置、登录回调与原生交互终端。
// 原因：AGY 个人订阅必须通过未修改的官方二进制运行，严禁继承 GEMINI_API_KEY 或网关凭据；
// 所有登录、回调与登出操作通过 actions 锁串行化，避免并发破坏同一私有目录。
type AGY struct {
	root      string
	binary    string
	browser   string
	statusCmd agyCommand
	loginCmd  agyCommand
	logoutCmd agyCommand

	actions sync.Mutex
	mu      sync.Mutex
	owner   string
	attempt *agyLogin
	closed  bool
}

type agyLogin struct {
	dir    string
	cancel context.CancelFunc
	done   chan struct{}
}

// NewAGY 为指定私有目录创建 AGY 原生订阅客户端。
// 输入：root 为沙箱私有绝对路径（如 /home/fusion/.fusion/skybot-subscriptions/agy）。
// 输出：隔离运行的 AGY 句柄，默认指向 /usr/local/bin/agy。
func NewAGY(root string) *AGY {
	return &AGY{
		root: root, binary: agyBinary, browser: agyBrowserPath,
		statusCmd: func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, agyBinary, "auth", "status", "--json")
		},
		loginCmd: func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, agyBinary, "auth", "login")
		},
		logoutCmd: func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, agyBinary, "auth", "logout")
		},
	}
}

func (a *AGY) environment() ([]string, error) {
	home, config, err := prepareNativeProfile(a.root)
	if err != nil {
		return nil, errAGYProfile
	}
	return []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + config,
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"AGY_CONFIG_DIR=" + config,
		nativeTerminalPath,
		"LANG=C.UTF-8",
	}, nil
}

// Command 返回个人终端抽屉要启动的官方 agy 命令。
// 始终开启 IsolatedEnvironment，确保不会泄漏宿主机 GEMINI_API_KEY / GOOGLE_API_KEY / 网关变量。
func (a *AGY) Command() (terminalbroker.Command, error) {
	return buildIsolatedTerminalCommand(a.binary, a.environment, errAGYProfile)
}

func agyState(state string) agentbotv1.SubscriptionStatus {
	return agentbotv1.SubscriptionStatus{Provider: agentbotv1.AGYSubscriptionProvider, State: state}
}

// Status 返回当前 AGY 登录状态，或在授权进行中返回官方 Google 登录链接。
func (a *AGY) Status(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	attempt, err := a.ownerAttempt(owner)
	if err != nil {
		return agyState("failed"), err
	}
	if status, active := attempt.status(); active {
		return status, nil
	}
	status, err := a.profileStatus(ctx)
	if err == nil && attempt != nil && status.State == "signed_out" {
		return agyState("failed"), nil
	}
	return status, err
}

// Start 为所有者启动官方 agy 登录流程。未登录时返回 pending，由后续轮询取回官方链接。
func (a *AGY) Start(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	a.actions.Lock()
	defer a.actions.Unlock()

	attempt, err := a.ownerAttempt(owner)
	if err != nil {
		return agyState("failed"), err
	}
	return startNativeLogin(ctx, agentbotv1.AGYSubscriptionProvider, attempt.status, a.profileStatus, a.launchLogin)
}

// Complete 校验浏览器回调地址的端口、路径与 state 后，转发给沙箱内 agy 本地回环监听器。
func (a *AGY) Complete(ctx context.Context, owner, rawCallback string) (agentbotv1.SubscriptionStatus, error) {
	a.actions.Lock()
	defer a.actions.Unlock()

	attempt, err := a.ownerAttempt(owner)
	if err != nil {
		return agyState("failed"), err
	}
	status, active := attempt.status()
	if !active || status.AuthorizationURL == "" {
		return agyState("failed"), ErrInvalidCallback
	}
	callbackURL, err := agentbotv1.ParseSubscriptionCallbackURL(agentbotv1.AGYSubscriptionProvider, rawCallback)
	if err != nil {
		return status, ErrInvalidCallback
	}
	port, cbPath, err := matchAGYCallback(status.AuthorizationURL, callbackURL)
	if err != nil {
		return status, err
	}
	if err := deliverAGYLoopback(ctx, port, cbPath, callbackURL.RawQuery); err != nil {
		return agyState("failed"), err
	}
	if err := waitAGYAttemptDone(ctx, attempt); err != nil {
		return agyState("failed"), err
	}
	final, err := a.profileStatus(ctx)
	if err == nil && final.State == "signed_out" {
		return agyState("failed"), nil
	}
	return final, err
}

// Cancel 取消尚未完成的登录进程并回读实际账号状态。
func (a *AGY) Cancel(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	a.actions.Lock()
	defer a.actions.Unlock()
	return a.cancelLogin(ctx, owner)
}

// Logout 结束待授权进程并调用官方 agy auth logout 清理私有登录态。
func (a *AGY) Logout(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	a.actions.Lock()
	defer a.actions.Unlock()
	return runNativeLogout(ctx, owner, agyStopLimit, a)
}

func (a *AGY) logoutProvider() string {
	return agentbotv1.AGYSubscriptionProvider
}

func (a *AGY) logoutCommand(ctx context.Context) (*exec.Cmd, error) {
	return a.authCommand(ctx, a.logoutCmd)
}

// Close 关闭进行中的登录尝试并回收临时目录。
func (a *AGY) Close(ctx context.Context) {
	a.mu.Lock()
	a.closed = true
	attempt := a.attempt
	a.mu.Unlock()
	_ = attempt.stop(context.WithoutCancel(ctx))
}

func (a *AGY) cancelLogin(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	attempt, err := a.ownerAttempt(owner)
	if err != nil {
		return agyState("failed"), err
	}
	if err = attempt.stop(ctx); err != nil {
		return agyState("failed"), err
	}
	a.mu.Lock()
	a.attempt = nil
	a.mu.Unlock()
	return a.profileStatus(ctx)
}

func (a *AGY) ownerAttempt(owner string) (*agyLogin, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || strings.TrimSpace(owner) == "" || (a.owner != "" && a.owner != owner) {
		return nil, errAGYProfile
	}
	a.owner = owner
	return a.attempt, nil
}

func (a *AGY) authCommand(ctx context.Context, command agyCommand) (*exec.Cmd, error) {
	spec, err := a.Command()
	if err != nil {
		return nil, err
	}
	cmd := command(ctx)
	cmd.Dir = filepath.Join(a.root, "home")
	cmd.Env = spec.Env
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	processgroup.ConfigureCancellation(cmd)
	return cmd, nil
}

func (a *AGY) launchLogin(ctx context.Context) error {
	dir, err := os.MkdirTemp("/tmp", "fusion-agy-auth-")
	if err != nil {
		return errAGYProfile
	}
	attempt := &agyLogin{dir: dir, done: make(chan struct{})}
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agyLoginLimit)
	attempt.cancel = cancel
	cmd, err := a.authCommand(runCtx, a.loginCmd)
	if err != nil {
		attempt.cleanup()
		return err
	}
	cmd.Env = append(cmd.Env, "BROWSER="+a.browser, "FUSION_AGY_AUTH_URL_FILE="+attempt.urlPath())
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		attempt.cleanup()
		return errAGYProfile
	}
	a.attempt = attempt
	go func() {
		_ = cmd.Run()
		attempt.cleanup()
	}()
	a.mu.Unlock()
	return nil
}

func (a *AGY) profileStatus(ctx context.Context) (agentbotv1.SubscriptionStatus, error) {
	configDir := filepath.Join(a.root, "config")
	return queryNativeProfileStatus(
		ctx,
		agentbotv1.AGYSubscriptionProvider,
		func(cmdCtx context.Context) (*exec.Cmd, error) { return a.authCommand(cmdCtx, a.statusCmd) },
		func(raw []byte, exitedOK bool) string { return agyProfileState(raw, configDir, exitedOK) },
	)
}

type agyAccountStatus struct {
	LoggedIn        *bool  `json:"loggedIn"`
	AuthMethod      string `json:"authMethod"`
	ConfigDirectory string `json:"configDirectory"`
}

func agyProfileState(raw []byte, configDir string, exitedOK bool) string {
	var account agyAccountStatus
	if json.Unmarshal(raw, &account) != nil || account.LoggedIn == nil || account.AuthMethod == "" {
		return "failed"
	}
	if account.ConfigDirectory == "" {
		return "unavailable"
	}
	if account.ConfigDirectory != configDir || *account.LoggedIn != exitedOK {
		return "failed"
	}
	return classifyAGYAuthMethod(account.AuthMethod, *account.LoggedIn)
}

func classifyAGYAuthMethod(method string, loggedIn bool) string {
	switch method {
	case "google", "antigravity", "oauth":
		if loggedIn {
			return "connected"
		}
		return "failed"
	case "none":
		if !loggedIn {
			return "signed_out"
		}
		return "failed"
	case "api_key", "adc", "service_account":
		return "signed_out"
	default:
		return "failed"
	}
}

func matchAGYCallback(authURL string, callbackURL *url.URL) (string, string, error) {
	parsedAuth, err := url.Parse(authURL)
	if err != nil {
		return "", "", ErrInvalidCallback
	}
	authQuery := parsedAuth.Query()
	redirectURI, err := url.Parse(authQuery.Get("redirect_uri"))
	if err != nil || redirectURI.Port() == "" ||
		callbackURL.Port() != redirectURI.Port() || callbackURL.Path != redirectURI.Path {
		return "", "", ErrInvalidCallback
	}
	expectedState := authQuery.Get("state")
	actualState := callbackURL.Query().Get("state")
	if expectedState == "" || subtle.ConstantTimeCompare([]byte(actualState), []byte(expectedState)) != 1 {
		return "", "", ErrInvalidCallback
	}
	return redirectURI.Port(), redirectURI.Path, nil
}

func deliverAGYLoopback(ctx context.Context, port, cbPath, rawQuery string) error {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	target := "http://127.0.0.1:" + port + cbPath + "?" + rawQuery
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	client := safehttp.NewDirect(10 * time.Second)
	res, err := client.Do(req)
	if err != nil {
		return errors.New("AGY callback listener unavailable")
	}
	_ = res.Body.Close()
	if res.StatusCode >= 400 {
		return errors.New("AGY rejected callback")
	}
	return nil
}

func waitAGYAttemptDone(ctx context.Context, attempt *agyLogin) error {
	waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	select {
	case <-attempt.done:
		return nil
	case <-waitCtx.Done():
		return waitCtx.Err()
	}
}

func (l *agyLogin) urlPath() string {
	return filepath.Join(l.dir, nativeAuthURLFilename)
}

func (l *agyLogin) cleanup() {
	l.cancel()
	_ = os.RemoveAll(l.dir)
	close(l.done)
}

func (l *agyLogin) status() (agentbotv1.SubscriptionStatus, bool) {
	if l == nil {
		return agyState("signed_out"), false
	}
	select {
	case <-l.done:
		return agyState("signed_out"), false
	default:
	}
	status := agyState("pending")
	link, err := l.readURL()
	if errors.Is(err, os.ErrNotExist) {
		return status, true
	}
	if err != nil || !agentbotv1.ValidSubscriptionAuthorizationURL(agentbotv1.AGYSubscriptionProvider, link) {
		l.cancel()
		return agyState("failed"), true
	}
	status.AuthorizationURL = link
	return status, true
}

func (l *agyLogin) readURL() (string, error) {
	return readRestrictedURLFile(l.dir, agyURLLimit, errAGYProfile)
}

func (l *agyLogin) stop(ctx context.Context) error {
	if l == nil {
		return nil
	}
	l.cancel()
	timeout, cancel := context.WithTimeout(ctx, agyStopLimit)
	defer cancel()
	select {
	case <-l.done:
		return nil
	case <-timeout.Done():
		return timeout.Err()
	}
}
