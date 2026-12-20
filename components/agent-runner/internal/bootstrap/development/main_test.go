package development

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/terminalbroker"
	"github.com/coder/websocket"
)

func TestManagedTerminalHealthNegotiatesNativeProtocolWithoutOpeningShell(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(newTerminalHandler(http.NotFoundHandler()))
	defer server.Close()
	connection, response, err := websocket.Dial(context.Background(), strings.Replace(server.URL, "http://", "ws://", 1)+"/healthz", &websocket.DialOptions{Subprotocols: []string{terminalbroker.Subprotocol}})
	if response != nil && response.Body != nil {
		defer response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer connection.CloseNow()
	if connection.Subprotocol() != terminalbroker.Subprotocol {
		t.Fatalf("subprotocol = %q", connection.Subprotocol())
	}
}

func TestManagedServicePortsComeFromRuntimeManifestEnvironment(t *testing.T) {
	t.Parallel()
	values := map[string]string{"FUSION_WORKSPACE_API_PORT": "18081", "FUSION_TERMINAL_PORT": "27681"}
	lookup := func(name string) (string, bool) { value, ok := values[name]; return value, ok }
	for name, want := range values {
		got, err := managedServicePort(lookup, name, "1")
		if err != nil || got != want {
			t.Fatalf("managedServicePort(%s) = %q, %v; want %q", name, got, err, want)
		}
	}
	values["FUSION_TERMINAL_PORT"] = "70000"
	if _, err := managedServicePort(lookup, "FUSION_TERMINAL_PORT", defaultTerminalPort); err == nil {
		t.Fatal("invalid managed service port was accepted")
	}
}

func TestAgentSessionGenerationSupportsOnlyLegacyBuiltinFallback(t *testing.T) {
	t.Parallel()
	if got, err := agentSessionGeneration(func(string) (string, bool) { return "", false }); err != nil || got != 1 {
		t.Fatalf("legacy generation = %d, %v", got, err)
	}
	if got, err := agentSessionGeneration(func(string) (string, bool) { return "9", true }); err != nil || got != 9 {
		t.Fatalf("explicit generation = %d, %v", got, err)
	}
	for _, value := range []string{"0", "bad", "-1"} {
		if _, err := agentSessionGeneration(func(string) (string, bool) { return value, true }); err == nil {
			t.Fatalf("invalid generation %q accepted", value)
		}
	}
}

func TestDevelopmentTerminalTargetUsesZshLoginShell(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest("GET", "http://development/api/v1/workspaces/workspace-a/development-environments/env-a/terminal/ws", nil)
	request.Header.Set("X-Forwarded-User", "user-a")

	target, err := resolveTerminalTarget("user-a", "env-a", request)
	if err != nil {
		t.Fatal(err)
	}
	if target.Command.Path != "/usr/bin/zsh" || !reflect.DeepEqual(target.Command.Args, []string{"-l", "-o", "nohup", "-o", "nocheckjobs"}) || !reflect.DeepEqual(target.Command.Env, []string{"SHELL=/usr/bin/zsh"}) {
		t.Fatalf("expected zsh login shell with nohup, got %#v", target.Command)
	}
	if target.Command.Dir != "/workspace" {
		t.Fatalf("expected /workspace, got %q", target.Command.Dir)
	}
}

func TestDevelopmentTerminalTargetRejectsWrongPathOrMissingUser(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		path   string
		userID string
	}{
		{name: "wrong environment", path: "http://development/api/v1/workspaces/workspace-a/development-environments/env-b/terminal/ws", userID: "user-a"},
		{name: "wrong owner", path: "http://development/api/v1/workspaces/workspace-a/development-environments/env-a/terminal/ws", userID: "user-b"},
		{name: "missing forwarded user", path: "http://development/api/v1/workspaces/workspace-a/development-environments/env-a/terminal/ws"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest("GET", testCase.path, nil)
			request.Header.Set("X-Forwarded-User", testCase.userID)
			if _, err := resolveTerminalTarget("user-a", "env-a", request); err == nil {
				t.Fatalf("expected request %q to be rejected", testCase.path)
			}
		})
	}
}

func TestPrepareDevelopmentRuntimeEnvAndStartupClose(t *testing.T) {
	home := developmentToolsTestHome(t)
	seed := filepath.Join(t.TempDir(), "rustup-seed")
	if err := os.MkdirAll(filepath.Join(seed, "toolchains"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "settings.toml"), []byte("version = \"12\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RUSTUP_HOME", "")
	t.Setenv("GOTOOLCHAIN", "")
	t.Setenv("FUSION_AGENT_CLI_PLAN", "")
	t.Setenv("FUSION_ARTIFACT_CONFIG_SECRET", "")
	tokenFile := filepath.Join(t.TempDir(), "memory-token")
	if err := os.WriteFile(tokenFile, []byte(strings.Repeat("t", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_PROJECT_MEMORY_URL", "https://memory.internal")
	t.Setenv("FUSION_PROJECT_MEMORY_TOKEN", "")
	t.Setenv("FUSION_PROJECT_MEMORY_TOKEN_FILE", tokenFile)
	runtimeDir := filepath.Join(t.TempDir(), "runtime")

	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workspace, ".fusion"), 0o700); err != nil {
		t.Fatal(err)
	}
	paths := developmentStartupPaths{
		workspace:  workspace,
		home:       home,
		runtimeDir: runtimeDir,
		rustupSeed: seed,
	}
	if err := prepareDevelopmentRuntimeEnv(t.Context(), paths.home, paths.runtimeDir, paths.rustupSeed); err != nil {
		t.Fatalf("prepareDevelopmentRuntimeEnv: %v", err)
	}
	startup, err := prepareDevelopmentIOStartup(t.Context(), "user-a", "env-a", 3, paths)
	if err != nil {
		t.Fatalf("prepareDevelopmentIOStartup: %v", err)
	}
	if startup.editor == nil || startup.conversationStore == nil || startup.metricRuntime == nil || startup.conversationRecorder == nil {
		t.Fatalf("unexpected nil startup fields: %+v", startup)
	}
	startup.close(t.Context())
	if _, err := os.Stat(runtimeDir); err != nil {
		t.Fatalf("runtimeDir not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".zshrc")); err != nil {
		t.Fatalf(".zshrc not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".fusion", "tool-env-cache.json")); err != nil {
		t.Fatalf("tool-env-cache.json not created: %v", err)
	}

	// Failure path cleans up partial startup artifacts without leaking.
	badPaths := developmentStartupPaths{
		workspace:  "relative-not-abs",
		home:       home,
		runtimeDir: runtimeDir,
		rustupSeed: seed,
	}
	if _, err := prepareDevelopmentIOStartup(t.Context(), "user-a", "env-a", 3, badPaths); err == nil {
		t.Fatal("expected relative workspace to fail IO startup")
	}
}

func TestRegisterDevelopmentLifecycleRoutesPostRestore(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	activity := runtimeactivity.New()
	credDir := filepath.Join(t.TempDir(), "creds")
	mux := http.NewServeMux()
	registerDevelopmentLifecycle(ctx, mux, "user-a", 5, activity, credDir)

	// POST /internal/v1/lifecycle/post-restore
	req := httptest.NewRequest(http.MethodPost, lifecycle.PostRestorePath, bytes.NewBufferString(`{"restoreEpoch":1,"credentials":{"TOKEN":"abc"}}`))
	req.Header.Set("X-Forwarded-User", "user-a")
	req.Header.Set("X-Fusion-Runtime-Generation", "5")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("post-restore = %d: %s", rec.Code, rec.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(credDir, "TOKEN")); err != nil || string(data) != "abc" {
		t.Fatalf("credential = %q, %v", string(data), err)
	}
}
