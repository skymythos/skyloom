package development

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/terminalbroker"
)

type nativeCommandProbe struct {
	calls   int
	command terminalbroker.Command
	err     error
}

func (c *nativeCommandProbe) Command() (terminalbroker.Command, error) {
	c.calls++
	return c.command, c.err
}

func TestNativeTerminalSelectsOnlyTheOwningSandbox(t *testing.T) {
	for _, provider := range []string{"claude-code", "codex", "qwen-code", "agy"} {
		t.Run(provider, func(t *testing.T) {
			testNativeTerminalTarget(t, provider)
		})
	}
}

func testNativeTerminalTarget(t *testing.T, provider string) {
	t.Helper()
	const base = "/api/v1/workspaces/workspace-a/development-environments/env-a"
	path := base + "/terminal/" + provider + "/ws"
	for _, tc := range []struct{ name, method, path, owner, generation, group string }{
		{"owner", http.MethodGet, path, "user-a", "5", ""},
		{"other owner", http.MethodGet, path, "user-b", "5", ""},
		{"old generation", http.MethodGet, path, "user-a", "4", ""},
		{"missing generation", http.MethodGet, path, "user-a", "", ""},
		{"group", http.MethodGet, path, "user-a", "5", "group"},
		{"alias", http.MethodGet, base + "/terminal/" + provider + "%2Fws", "user-a", "5", ""},
		{"other environment", http.MethodGet, strings.Replace(path, "env-a", "env-b", 1), "user-a", "5", ""},
		{"invalid workspace", http.MethodGet, strings.Replace(path, "workspace-a", "workspace/a", 1), "user-a", "5", ""},
		{"trailing slash", http.MethodGet, path + "/", "user-a", "5", ""},
		{"arguments", http.MethodGet, path + "?cmd=zsh", "user-a", "5", ""},
		{"bare query", http.MethodGet, path + "?", "user-a", "5", ""},
		{"post", http.MethodPost, path, "user-a", "5", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			targets, claude, codex, qwen, agy := probeTerminalTargets()
			request := httptest.NewRequest(tc.method, tc.path, nil)
			request.Header.Set("X-Forwarded-User", tc.owner)
			request.Header.Set("X-Fusion-Runtime-Generation", tc.generation)
			request.Header.Set("X-Fusion-Group-Id", tc.group)
			target, err := targets.resolve(t.Context(), request)
			if tc.name != "owner" {
				if !errors.Is(err, terminalbroker.ErrForbidden) || claude.calls+codex.calls+qwen.calls+agy.calls != 0 {
					t.Fatal("invalid target reached the native launcher")
				}
				return
			}
			wantPath := "/usr/local/bin/" + provider
			if provider == "qwen-code" {
				wantPath = "/usr/local/bin/qwen"
			}
			if err != nil || claude.calls+codex.calls+qwen.calls+agy.calls != 1 || !target.Transient || !target.Command.IsolatedEnvironment ||
				target.UserID != "user-a" || target.ID != "user-a/development-environment/env-a/"+provider ||
				target.Command.Path != wantPath || target.Command.Dir != "/workspace" {
				t.Fatalf("unexpected native target: %#v, %v", target, err)
			}
		})
	}
}

func TestNativeTerminalUnavailableNeverFallsBackToShell(t *testing.T) {
	t.Parallel()
	targets, claude, codex, qwen, agy := probeTerminalTargets()
	codex.err = errors.New("unavailable")
	const path = "/api/v1/workspaces/workspace-a/development-environments/env-a/terminal/"
	request := httptest.NewRequest(http.MethodGet, path+"codex/ws", nil)
	request.Header.Set("X-Forwarded-User", "user-a")
	request.Header.Set("X-Fusion-Runtime-Generation", "5")
	if _, err := targets.resolve(t.Context(), request); !errors.Is(err, terminalbroker.ErrForbidden) || codex.calls != 1 || claude.calls != 0 || qwen.calls != 0 || agy.calls != 0 {
		t.Fatalf("failed launch selected another terminal: %v", err)
	}

	request = httptest.NewRequest(http.MethodGet, path+"ws", nil)
	request.Header.Set("X-Forwarded-User", "user-a")
	target, err := targets.resolve(t.Context(), request)
	if err != nil || target.Transient || target.Command.Path != "/usr/bin/zsh" || codex.calls != 1 || claude.calls != 0 || qwen.calls != 0 || agy.calls != 0 {
		t.Fatalf("unexpected ordinary terminal: %#v, %v", target, err)
	}
}

func probeTerminalTargets() (sandboxTerminalTargets, *nativeCommandProbe, *nativeCommandProbe, *nativeCommandProbe, *nativeCommandProbe) {
	claude := &nativeCommandProbe{command: terminalbroker.Command{Path: "/usr/local/bin/claude-code", Dir: "/workspace", IsolatedEnvironment: true}}
	codex := &nativeCommandProbe{command: terminalbroker.Command{Path: "/usr/local/bin/codex", Dir: "/workspace", IsolatedEnvironment: true}}
	qwen := &nativeCommandProbe{command: terminalbroker.Command{Path: "/usr/local/bin/qwen", Dir: "/workspace", IsolatedEnvironment: true}}
	agy := &nativeCommandProbe{command: terminalbroker.Command{Path: "/usr/local/bin/agy", Dir: "/workspace", IsolatedEnvironment: true}}
	return sandboxTerminalTargets{owner: "user-a", environment: "env-a", generation: 5, claude: claude, codex: codex, qwen: qwen, agy: agy}, claude, codex, qwen, agy
}
