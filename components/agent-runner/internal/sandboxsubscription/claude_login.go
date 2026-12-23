package sandboxsubscription

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const (
	claudeLoginLimit = 8 * time.Minute
	claudeStopLimit  = 5 * time.Second
	claudeURLLimit   = 4096
)

type claudeLogin struct {
	dir    string
	cancel context.CancelFunc
	done   chan struct{}
}

// Status 返回原生账号状态，或待授权任务通过 BROWSER 提供的登录链接。
func (c *Claude) Status(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	attempt, err := c.ownerAttempt(owner)
	if err != nil {
		return claudeState("failed"), err
	}
	if status, active := attempt.status(); active {
		return status, nil
	}
	status, err := c.profileStatus(ctx)
	if err == nil && attempt != nil && status.State == "signed_out" {
		return claudeState("failed"), nil
	}
	return status, err
}

// Start 为所有者启动官方 Claude Code 登录。返回 pending 后可轮询 Status 取得登录链接。
func (c *Claude) Start(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	c.actions.Lock()
	defer c.actions.Unlock()

	attempt, err := c.ownerAttempt(owner)
	if err != nil {
		return claudeState("failed"), err
	}
	return startNativeLogin(ctx, agentbotv1.ClaudeSubscriptionProvider, attempt.status, c.profileStatus, c.launchLogin)
}

// Complete forwards a validated external browser callback URL to the pending
// Claude Code loopback listener inside the owner's Sandbox.
func (c *Claude) Complete(ctx context.Context, owner, rawCallback string) (agentbotv1.SubscriptionStatus, error) {
	c.actions.Lock()
	defer c.actions.Unlock()

	attempt, err := c.ownerAttempt(owner)
	if err != nil {
		return claudeState("failed"), err
	}
	status, active := attempt.status()
	if !active || status.AuthorizationURL == "" {
		return claudeState("failed"), ErrInvalidCallback
	}
	callbackURL, err := agentbotv1.ParseSubscriptionCallbackURL(agentbotv1.ClaudeSubscriptionProvider, rawCallback)
	if err != nil {
		return status, ErrInvalidCallback
	}
	port, err := matchClaudeAttemptCallback(status.AuthorizationURL, callbackURL)
	if err != nil {
		return status, err
	}
	if err := deliverClaudeLoopback(ctx, port, callbackURL.RawQuery); err != nil {
		return claudeState("failed"), err
	}
	if err := waitClaudeAttemptDone(ctx, attempt); err != nil {
		return claudeState("failed"), err
	}
	final, err := c.profileStatus(ctx)
	if err == nil && final.State == "signed_out" {
		return claudeState("failed"), nil
	}
	return final, err
}

func matchClaudeAttemptCallback(authURL string, callbackURL *url.URL) (string, error) {
	parsedAuth, err := url.Parse(authURL)
	if err != nil {
		return "", ErrInvalidCallback
	}
	authQuery := parsedAuth.Query()
	redirectURI, err := url.Parse(authQuery.Get("redirect_uri"))
	if err != nil || redirectURI.Port() == "" || callbackURL.Port() != redirectURI.Port() {
		return "", ErrInvalidCallback
	}
	expectedState := authQuery.Get("state")
	actualState := callbackURL.Query().Get("state")
	if expectedState == "" || subtle.ConstantTimeCompare([]byte(actualState), []byte(expectedState)) != 1 {
		return "", ErrInvalidCallback
	}
	return redirectURI.Port(), nil
}

func deliverClaudeLoopback(ctx context.Context, port, rawQuery string) error {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	target := "http://127.0.0.1:" + port + "/callback?" + rawQuery
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	client := safehttp.NewDirect(10 * time.Second)
	res, err := client.Do(req)
	if err != nil {
		return errors.New("Claude Code callback listener unavailable")
	}
	_ = res.Body.Close()
	if res.StatusCode >= 400 {
		return errors.New("Claude Code rejected callback")
	}
	return nil
}

func waitClaudeAttemptDone(ctx context.Context, attempt *claudeLogin) error {
	waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	select {
	case <-attempt.done:
		return nil
	case <-waitCtx.Done():
		return waitCtx.Err()
	}
}

// Cancel 停止本次授权并回读账号状态，保留已写入配置的原生登录。
func (c *Claude) Cancel(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	c.actions.Lock()
	defer c.actions.Unlock()

	return c.cancelLogin(ctx, owner)
}

// Logout 终止待授权进程，或从同一个私有配置中退出原生 Claude 账号。
func (c *Claude) Logout(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	c.actions.Lock()
	defer c.actions.Unlock()
	return runNativeLogout(ctx, owner, claudeStopLimit, c)
}

func (c *Claude) logoutProvider() string {
	return agentbotv1.ClaudeSubscriptionProvider
}

func (c *Claude) logoutCommand(ctx context.Context) (*exec.Cmd, error) {
	return c.authCommand(ctx, c.logoutCmd)
}

func (c *Claude) cancelLogin(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	attempt, err := c.ownerAttempt(owner)
	if err != nil {
		return claudeState("failed"), err
	}
	if err = attempt.stop(ctx); err != nil {
		return claudeState("failed"), err
	}
	c.mu.Lock()
	c.attempt = nil
	c.mu.Unlock()
	return c.profileStatus(ctx)
}

// Close 取消待授权进程，并在有限时间内等待进程及其私有临时文件清理。
func (c *Claude) Close(ctx context.Context) {
	c.mu.Lock()
	c.closed = true
	attempt := c.attempt
	c.mu.Unlock()
	_ = attempt.stop(context.WithoutCancel(ctx))
}

func (c *Claude) ownerAttempt(owner string) (*claudeLogin, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || strings.TrimSpace(owner) == "" || (c.owner != "" && c.owner != owner) {
		return nil, errClaudeProfile
	}
	c.owner = owner
	return c.attempt, nil
}

func (c *Claude) authCommand(ctx context.Context, command claudeCommand) (*exec.Cmd, error) {
	spec, err := c.Command()
	if err != nil {
		return nil, err
	}
	// Authentication commands must not load settings or hooks from a working tree.
	cmd := command(ctx)
	cmd.Dir = filepath.Join(c.root, "home")
	cmd.Env = spec.Env
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	processgroup.ConfigureCancellation(cmd)
	return cmd, nil
}

func (c *Claude) launchLogin(ctx context.Context) error {
	attempt, err := newClaudeLogin()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), claudeLoginLimit)
	attempt.cancel = cancel
	cmd, err := c.authCommand(ctx, c.loginCmd)
	if err != nil {
		attempt.cleanup()
		return err
	}
	cmd.Env = append(cmd.Env, "BROWSER="+c.browser,
		"FUSION_CLAUDE_AUTH_URL_FILE="+attempt.urlPath())

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		attempt.cleanup()
		return errClaudeProfile
	}
	c.attempt = attempt
	go func() {
		// Only the official client's subsequent profile status proves login.
		_ = cmd.Run()
		attempt.cleanup()
	}()
	c.mu.Unlock()
	return nil
}

func newClaudeLogin() (*claudeLogin, error) {
	dir, err := os.MkdirTemp("/tmp", "fusion-claude-auth-")
	if err != nil {
		return nil, errClaudeProfile
	}
	return &claudeLogin{dir: dir, done: make(chan struct{})}, nil
}

func (a *claudeLogin) urlPath() string {
	return filepath.Join(a.dir, nativeAuthURLFilename)
}

func (a *claudeLogin) cleanup() {
	a.cancel()
	_ = os.RemoveAll(a.dir)
	close(a.done)
}

func (a *claudeLogin) status() (agentbotv1.SubscriptionStatus, bool) {
	if a == nil {
		return claudeState("signed_out"), false
	}
	select {
	case <-a.done:
		return claudeState("signed_out"), false
	default:
	}
	status := claudeState("pending")
	link, err := a.readURL()
	if errors.Is(err, os.ErrNotExist) {
		return status, true
	}
	if err != nil || !agentbotv1.ValidSubscriptionAuthorizationURL(agentbotv1.ClaudeSubscriptionProvider, link) {
		a.cancel()
		return claudeState("failed"), true
	}
	status.AuthorizationURL = link
	return status, true
}

func (a *claudeLogin) readURL() (string, error) {
	return readRestrictedURLFile(a.dir, claudeURLLimit, errClaudeProfile)
}

func (a *claudeLogin) stop(ctx context.Context) error {
	if a == nil {
		return nil
	}
	a.cancel()
	timeout, cancel := context.WithTimeout(ctx, claudeStopLimit)
	defer cancel()
	select {
	case <-a.done:
		return nil
	case <-timeout.Done():
		return timeout.Err()
	}
}
