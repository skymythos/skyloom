package development

import (
	"context"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/terminalbroker"
)

const (
	claudeCodeTerminalSuffix = "/terminal/claude-code/ws"
	codexTerminalSuffix      = "/terminal/codex/ws"
	qwenCodeTerminalSuffix   = "/terminal/qwen-code/ws"
	agyTerminalSuffix        = "/terminal/agy/ws"
)

type nativeTerminalCommand interface {
	Command() (terminalbroker.Command, error)
}

type sandboxTerminalTargets struct {
	owner       string
	environment string
	generation  uint64
	claude      nativeTerminalCommand
	codex       nativeTerminalCommand
	qwen        nativeTerminalCommand
	agy         nativeTerminalCommand
}

func (s sandboxTerminalTargets) resolve(_ context.Context, r *http.Request) (terminalbroker.Target, error) {
	switch {
	case strings.HasSuffix(r.URL.Path, claudeCodeTerminalSuffix):
		return s.resolveNative(r, claudeCodeTerminalSuffix, "claude-code", s.claude)
	case strings.HasSuffix(r.URL.Path, codexTerminalSuffix):
		return s.resolveNative(r, codexTerminalSuffix, "codex", s.codex)
	case strings.HasSuffix(r.URL.Path, qwenCodeTerminalSuffix):
		return s.resolveNative(r, qwenCodeTerminalSuffix, "qwen-code", s.qwen)
	case strings.HasSuffix(r.URL.Path, agyTerminalSuffix):
		return s.resolveNative(r, agyTerminalSuffix, "agy", s.agy)
	default:
		return resolveTerminalTarget(s.owner, s.environment, r)
	}
}

// resolveNative 把精确的终端路由绑定到当前 Sandbox 的所有者及代数。
// 例如 env-a 的所有者以当前代数访问 /terminal/codex/ws 时得到一次性 Codex PTY，
// 旧代数或携带命令参数的请求在准备 CLI 前即被拒绝。工作区成员身份由代理验证。
func (s sandboxTerminalTargets) resolveNative(r *http.Request, suffix, terminalID string, launcher nativeTerminalCommand) (terminalbroker.Target, error) {
	if launcher == nil || !isSandboxSubscriptionOwner(r, s.owner, s.generation) || !validNativeTerminalRequest(r, s.environment, suffix) {
		return terminalbroker.Target{}, terminalbroker.ErrForbidden
	}
	command, err := launcher.Command()
	if err != nil || !command.IsolatedEnvironment {
		return terminalbroker.Target{}, terminalbroker.ErrForbidden
	}
	return terminalbroker.Target{
		ID: s.owner + "/development-environment/" + s.environment + "/" + terminalID, UserID: s.owner,
		Command: command, Transient: true,
	}, nil
}

func validNativeTerminalRequest(r *http.Request, environment, suffix string) bool {
	path := r.URL.Path
	if r.Method != http.MethodGet || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != path {
		return false
	}
	tail, hasPrefix := strings.CutPrefix(path, "/api/v1/workspaces/")
	workspace, hasSuffix := strings.CutSuffix(tail, "/development-environments/"+environment+suffix)
	return hasPrefix && hasSuffix && subscriptionWorkspaceID.MatchString(workspace)
}
