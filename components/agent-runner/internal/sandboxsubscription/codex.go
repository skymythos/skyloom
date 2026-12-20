package sandboxsubscription

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/skybotplan"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/terminalbroker"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const codexBinary = "/usr/local/bin/codex"

var errCodexProfile = errors.New("Codex profile unavailable")

// Codex 管理 Sandbox 所有者的 OpenAI (Sign in with ChatGPT) 订阅与终端启动器。
type Codex struct {
	root           string
	binary         string
	upstreamOrigin string
	transport      http.RoundTripper

	actions       sync.Mutex
	mu            sync.Mutex
	owner         string
	closed        bool
	currentGen    string
	auth          *skybotplan.Authorization
	revision      string
	models        []agentbotv1.SubscriptionModel
	pending       *codexPendingLogin
	proxy         *openAISubscriptionProxy
	terminalToken string
}

type codexPendingLogin struct {
	genID            string
	dir              string
	auth             *skybotplan.Authorization
	attempt          skybotplan.ExternalAttempt
	authorizationURL string
}

// NewCodex 为指定的私有目录创建 OpenAI 订阅与 Codex 终端启动器。
func NewCodex(root string) *Codex {
	return &Codex{root: root, binary: codexBinary}
}

// Command 返回 Codex 交互终端命令；当已连接个人订阅时配置本地回环代理，
// 否则保留原生官方登录配置。
func (c *Codex) Command() (terminalbroker.Command, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return terminalbroker.Command{}, errCodexProfile
	}
	var baseURL, token, model string
	if c.auth != nil && c.proxy != nil && c.terminalToken != "" && len(c.models) > 0 {
		baseURL = "http://" + c.proxy.host + "/v1"
		token = c.terminalToken
		model = c.models[0].ID
	}
	c.mu.Unlock()

	if baseURL != "" {
		return codexSubscribedTerminalCommand(c.binary, c.root, model, baseURL, token)
	}
	return codexTerminalCommand(c.binary, c.root)
}

func codexExecutableReady(binary string) error {
	info, err := os.Stat(binary)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return errCodexProfile
	}
	return nil
}

func codexSubscribedTerminalCommand(binary, root, model, baseURL, token string) (terminalbroker.Command, error) {
	if err := codexExecutableReady(binary); err != nil {
		return terminalbroker.Command{}, err
	}
	home, config, err := prepareNativeProfile(root)
	if err != nil {
		return terminalbroker.Command{}, errCodexProfile
	}
	if err := writeCodexTerminalConfig(config, model, baseURL); err != nil {
		return terminalbroker.Command{}, errCodexProfile
	}
	return terminalbroker.Command{
		Path:                binary,
		Dir:                 "/workspace",
		Env:                 []string{"HOME=" + home, "CODEX_HOME=" + config, "SKYBOT_CODEX_LOCAL_TOKEN=" + token, nativeTerminalPath, "LANG=C.UTF-8"},
		IsolatedEnvironment: true,
	}, nil
}

func writeCodexTerminalConfig(configDir, model, baseURL string) error {
	modelJSON, _ := json.Marshal(model)
	endpointJSON, _ := json.Marshal(strings.TrimRight(baseURL, "/"))
	content := strings.Join([]string{
		"model = " + string(modelJSON),
		`model_provider = "openai_chatgpt_plan"`,
		`approval_policy = "never"`,
		`web_search = "disabled"`,
		`shell_environment_policy.exclude = ["SKYBOT_CODEX_LOCAL_TOKEN"]`,
		"",
		`[model_providers.openai_chatgpt_plan]`,
		`name = "ChatGPT plan"`,
		"base_url = " + string(endpointJSON),
		`env_key = "SKYBOT_CODEX_LOCAL_TOKEN"`,
		`wire_api = "responses"`,
		"requires_openai_auth = false",
		"supports_websockets = false",
		"",
	}, "\n")
	tmp := filepath.Join(configDir, ".config.toml.tmp")
	if err := os.WriteFile(tmp, []byte(content), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(configDir, "config.toml"))
}

func codexTerminalCommand(binary, root string) (terminalbroker.Command, error) {
	if err := codexExecutableReady(binary); err != nil {
		return terminalbroker.Command{}, err
	}
	home, config, err := prepareNativeProfile(root)
	if err != nil {
		return terminalbroker.Command{}, errCodexProfile
	}
	_ = os.Remove(filepath.Join(config, "config.toml"))
	return terminalbroker.Command{
		Path: binary,
		Dir:  "/workspace",
		Args: []string{
			"-c", `forced_login_method="chatgpt"`,
			"-c", `cli_auth_credentials_store="ephemeral"`,
			"-c", `model_provider="openai"`,
			"-c", `chatgpt_base_url="https://chatgpt.com/backend-api/"`,
			"-c", `openai_base_url="https://chatgpt.com/backend-api/codex"`,
		},
		Env:                 []string{"HOME=" + home, "CODEX_HOME=" + config, nativeTerminalPath, "LANG=C.UTF-8"},
		IsolatedEnvironment: true,
	}, nil
}
