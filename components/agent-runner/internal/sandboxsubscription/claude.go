package sandboxsubscription

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/terminalbroker"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// Claude 管理 Sandbox 所有者的原生 Claude Code 登录和交互命令。
type Claude struct {
	root      string
	binary    string
	browser   string
	statusCmd claudeCommand
	loginCmd  claudeCommand
	logoutCmd claudeCommand

	actions sync.Mutex // 序列化登录与退出对同一 native profile 的修改。
	mu      sync.Mutex // 保护所有者和当前授权任务，不跨外部 I/O 持有。
	owner   string
	attempt *claudeLogin
	closed  bool
}

const (
	claudeCodeBinary  = "/usr/local/bin/claude-code"
	claudeBrowserPath = "/opt/fusion/browser/claude-auth-capture.sh"
)

type claudeCommand func(context.Context) *exec.Cmd

// NewClaude 为指定的私有目录创建 Claude Code 客户端。
func NewClaude(root string) *Claude {
	return &Claude{
		root: root, binary: claudeCodeBinary, browser: claudeBrowserPath,
		statusCmd: func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, claudeCodeBinary, "auth", "status", "--json")
		},
		loginCmd: func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, claudeCodeBinary, "auth", "login", "--claudeai")
		},
		logoutCmd: func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, claudeCodeBinary, "auth", "logout")
		},
	}
}

var errClaudeProfile = errors.New("Claude Code profile unavailable")

func (c *Claude) environment() ([]string, error) {
	home, config, err := prepareNativeProfile(c.root)
	if err != nil {
		return nil, errClaudeProfile
	}
	return []string{"HOME=" + home, "CLAUDE_CONFIG_DIR=" + config, nativeTerminalPath, "LANG=C.UTF-8"}, nil
}

// Command 为所有者准备原生交互终端，沿用授权命令使用的私有配置。
func (c *Claude) Command() (terminalbroker.Command, error) {
	return buildIsolatedTerminalCommand(c.binary, c.environment, errClaudeProfile)
}

func claudeState(state string) agentbotv1.SubscriptionStatus {
	return agentbotv1.SubscriptionStatus{Provider: agentbotv1.ClaudeSubscriptionProvider, State: state}
}

func (c *Claude) profileStatus(ctx context.Context) (agentbotv1.SubscriptionStatus, error) {
	configDir := filepath.Join(c.root, "config")
	return queryNativeProfileStatus(
		ctx,
		agentbotv1.ClaudeSubscriptionProvider,
		func(cmdCtx context.Context) (*exec.Cmd, error) { return c.authCommand(cmdCtx, c.statusCmd) },
		func(raw []byte, exitedOK bool) string { return claudeProfileState(raw, configDir, exitedOK) },
	)
}

type claudeAccountStatus struct {
	LoggedIn        *bool  `json:"loggedIn"`
	AuthMethod      string `json:"authMethod"`
	ConfigDirectory string `json:"configDirectory"`
}

func claudeProfileState(raw []byte, configDirectory string, exitedSuccessfully bool) string {
	var account claudeAccountStatus
	if json.Unmarshal(raw, &account) != nil || account.LoggedIn == nil || account.AuthMethod == "" {
		return "failed"
	}
	// Older native clients did not identify their profile in the status JSON.
	if account.ConfigDirectory == "" {
		return "unavailable"
	}
	if account.ConfigDirectory != configDirectory || *account.LoggedIn != exitedSuccessfully {
		return "failed"
	}
	return claudeSignInState(account.AuthMethod, *account.LoggedIn)
}

func claudeSignInState(method string, loggedIn bool) string {
	switch {
	case method == "claude.ai" && loggedIn:
		return "connected"
	case method == "none" && !loggedIn:
		return "signed_out"
	}
	switch method {
	case "api_key", "api_key_helper", "oauth_token", "third_party":
		// Other native sign-in methods remain available inside the TUI.
		return "signed_out"
	default:
		return "failed"
	}
}
