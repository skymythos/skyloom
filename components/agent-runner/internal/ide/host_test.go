package ide

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestHostSharesOneCodeServerForUsersOnSameAttemptAndIsolatesAttempts(t *testing.T) {
	fixture := newFixture(t)
	writeBinding(t, fixture.bindings, runnerv1.SessionBinding{TaskID: "task-1", WorkNodeID: "code", Attempt: 1, RuntimeGeneration: 4, WorkDir: filepath.Join(fixture.worktrees, "code", "attempt-1"), Ownership: "runner", BindingRevision: 1})
	writeBinding(t, fixture.bindings, runnerv1.SessionBinding{TaskID: "task-1", WorkNodeID: "code", Attempt: 2, RuntimeGeneration: 4, WorkDir: filepath.Join(fixture.worktrees, "code", "attempt-2"), Ownership: "runner", BindingRevision: 1})

	first := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-1/g/4/worknodes/code/attempts/1/?folder=one", "user-1", "lease-1")
	second := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-1/g/4/worknodes/code/attempts/1/workbench.html", "user-2", "lease-2")
	third := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-1/g/4/worknodes/code/attempts/2/", "user-1", "lease-3")

	if first.Code != http.StatusOK || second.Code != http.StatusOK || third.Code != http.StatusOK {
		t.Fatalf("statuses = %d, %d, %d", first.Code, second.Code, third.Code)
	}
	if !strings.Contains(second.Body.String(), "path=/workbench.html") || !strings.Contains(second.Body.String(), "prefix=/runtime-ide/w/workspace-1/tasks/task-1/g/4/worknodes/code/attempts/1") || !strings.Contains(second.Body.String(), "host=console.example") || !strings.Contains(second.Body.String(), `fusion-workspace=""`) {
		t.Fatalf("proxied response = %q", second.Body.String())
	}
	if got := fixture.launcher.count(); got != 2 {
		t.Fatalf("code-server launches = %d, want one per attempt", got)
	}
}

func TestHostUsesTrustedBrowserAuthorityForCodeServer(t *testing.T) {
	fixture := newFixture(t)
	writeBinding(t, fixture.bindings, runnerv1.SessionBinding{TaskID: "task-1", WorkNodeID: "code", Attempt: 1, RuntimeGeneration: 4, WorkDir: filepath.Join(fixture.worktrees, "code", "attempt-1"), Ownership: "runner", BindingRevision: 1})

	request := httptest.NewRequest(http.MethodGet, "/runtime-ide/w/workspace-1/tasks/task-1/g/4/worknodes/code/attempts/1/", nil)
	request.Host = "fusion-task-task-1.fusion.svc.cluster.local:8082"
	request.Header.Set("X-Fusion-Workspace-ID", "workspace-1")
	request.Header.Set("X-Fusion-Task-ID", "task-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "4")
	request.Header.Set("X-Fusion-Stage-ID", "code")
	request.Header.Set("X-Fusion-Attempt", "1")
	request.Header.Set("X-Fusion-User-ID", "user-1")
	request.Header.Set("X-Fusion-Lease-ID", "lease-1")
	request.Header.Set("X-Fusion-IDE-Token", "test-internal-ide-token")
	request.Header.Set("X-Fusion-Public-Host", "console.example")
	recorder := httptest.NewRecorder()
	fixture.host.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "host=console.example") {
		t.Fatalf("proxied response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestHostFencesGenerationWorktreeAndMissingLease(t *testing.T) {
	fixture := newFixture(t)
	writeBinding(t, fixture.bindings, runnerv1.SessionBinding{TaskID: "task-1", WorkNodeID: "code", Attempt: 1, RuntimeGeneration: 5, WorkDir: filepath.Join(fixture.worktrees, "code", "attempt-1"), Ownership: "runner", BindingRevision: 2})

	stale := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-1/g/4/worknodes/code/attempts/1/", "user-1", "lease-1")
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale generation status = %d", stale.Code)
	}
	request := httptest.NewRequest(http.MethodGet, "/runtime-ide/w/workspace-1/tasks/task-1/g/5/worknodes/code/attempts/1/", nil)
	request.Header.Set("X-Fusion-Workspace-ID", "workspace-1")
	request.Header.Set("X-Fusion-Task-ID", "task-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "5")
	request.Header.Set("X-Fusion-Stage-ID", "code")
	request.Header.Set("X-Fusion-Attempt", "1")
	request.Header.Set("X-Fusion-User-ID", "user-1")
	recorder := httptest.NewRecorder()
	fixture.host.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("missing lease status = %d", recorder.Code)
	}

	writeBinding(t, fixture.bindings, runnerv1.SessionBinding{TaskID: "task-2", WorkNodeID: "code", Attempt: 1, RuntimeGeneration: 1, WorkDir: filepath.Join(fixture.worktrees, "..", "escape"), Ownership: "runner", BindingRevision: 1})
	escape := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-2/g/1/worknodes/code/attempts/1/", "user-1", "lease-2")
	if escape.Code != http.StatusConflict {
		t.Fatalf("escaped worktree status = %d", escape.Code)
	}
	if fixture.launcher.count() != 0 {
		t.Fatal("invalid routes must not launch code-server")
	}
}

func TestHostLaunchesPlainCodeServerForRunnerOwnedSession(t *testing.T) {
	fixture := newFixture(t)
	providerSocket := filepath.Join(fixture.bindings, "providers", "codex.sock")
	binding := runnerv1.SessionBinding{TaskID: "task-agent", WorkNodeID: "code", Attempt: 1, RuntimeGeneration: 6, WorkDir: filepath.Join(fixture.worktrees, "code", "attempt-agent"), AgentRuntime: "codex@1.2.0", NativeSessionID: "thread-native", ProviderSocket: providerSocket, Ownership: "runner", BindingRevision: 2}
	writeBinding(t, fixture.bindings, binding)

	response := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-agent/g/6/worknodes/code/attempts/1/", "user-1", "lease-1")
	if response.Code != http.StatusOK {
		t.Fatalf("Agent IDE response = %d: %s", response.Code, response.Body.String())
	}
	config := fixture.launcher.onlyConfig(t)
	wantBinding := runnerv1.SessionBindingPath(fixture.bindings, "task-agent", "code", 1)
	if strings.Join(config.Environment, "\n") != "FUSION_SESSION_BINDING="+wantBinding+"\nACP_SESSION_BINDING="+wantBinding {
		t.Fatalf("code-server environment = %#v", config.Environment)
	}
	starting := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-agent/g/6/worknodes/code/attempts/1/__fusion/readiness", "user-1", "lease-1")
	if starting.Code != http.StatusAccepted || !strings.Contains(starting.Body.String(), `"phase":"starting_code_server"`) {
		t.Fatalf("starting readiness = %d %s", starting.Code, starting.Body.String())
	}
	encoded, err := os.ReadFile(filepath.Join(config.UserDataDir, "User", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if json.Unmarshal(encoded, &settings) != nil || settings["extensions.autoUpdate"] != false || settings["telemetry.telemetryLevel"] != "off" || settings["workbench.startupEditor"] != "none" {
		t.Fatalf("plain code-server settings = %s", encoded)
	}
	termEnv, ok := settings["terminal.integrated.env.linux"].(map[string]any)
	if !ok || termEnv["FUSION_PROCESS_ORIGIN"] != "user" {
		t.Fatalf("missing terminal.integrated.env.linux FUSION_PROCESS_ORIGIN=user: %s", encoded)
	}
	for _, removed := range []string{"chatgpt.cliExecutable", "claudeCode.claudeProcessWrapper", "acpOfficialUi.provider", "fusion.sessionBootstrap.enabled", "extensions.supportNodeGlobalNavigator"} {
		if _, exists := settings[removed]; exists {
			t.Fatalf("removed extension setting %q is still present: %s", removed, encoded)
		}
	}

	binding.ProviderSocket = ""
	binding.Attempt = 2
	binding.WorkDir = filepath.Join(fixture.worktrees, "code", "attempt-broken")
	writeBinding(t, fixture.bindings, binding)
	broken := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-agent/g/6/worknodes/code/attempts/2/", "user-1", "lease-2")
	if broken.Code != http.StatusConflict {
		t.Fatalf("non-attachable Agent binding status = %d", broken.Code)
	}
}

func TestHostUsesSamePlainEditorSettingsForClaudeSession(t *testing.T) {
	fixture := newFixture(t)
	binding := runnerv1.SessionBinding{TaskID: "task-claude", WorkNodeID: "review", Attempt: 1, RuntimeGeneration: 2, WorkDir: filepath.Join(fixture.worktrees, "review", "attempt-1"), AgentRuntime: "claude@2.1.232", NativeSessionID: "session-native", ProviderSocket: filepath.Join(fixture.bindings, "providers", "claude.sock"), Ownership: "runner", BindingRevision: 1}
	writeBinding(t, fixture.bindings, binding)

	response := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-claude/g/2/worknodes/review/attempts/1/", "user-1", "lease-1")
	if response.Code != http.StatusOK {
		t.Fatalf("Agent IDE response = %d: %s", response.Code, response.Body.String())
	}
	config := fixture.launcher.onlyConfig(t)
	encoded, err := os.ReadFile(filepath.Join(config.UserDataDir, "User", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if json.Unmarshal(encoded, &settings) != nil || settings["extensions.autoUpdate"] != false || settings["workbench.startupEditor"] != "none" {
		t.Fatalf("plain code-server settings = %s", encoded)
	}
	if _, exists := settings["acpOfficialUi.provider"]; exists {
		t.Fatalf("provider-specific extension setting is still present: %s", encoded)
	}
}

func TestHostCopiesReadOnlyBundledExtensionsToWritableInstanceDirectory(t *testing.T) {
	fixture := newFixture(t)
	seed := filepath.Join(fixture.extensions, "skymythos-session")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	seedFile := filepath.Join(seed, "package.json")
	if err := os.WriteFile(seedFile, []byte(`{"name":"skymythos-session"}`), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(seed, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(seed, 0o755)
		_ = os.Chmod(seedFile, 0o644)
	})
	writeBinding(t, fixture.bindings, runnerv1.SessionBinding{TaskID: "task-seed", WorkNodeID: "code", Attempt: 1, RuntimeGeneration: 3, WorkDir: filepath.Join(fixture.worktrees, "seed"), Ownership: "runner", BindingRevision: 1})

	response := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-seed/g/3/worknodes/code/attempts/1/", "user-1", "lease-1")
	if response.Code != http.StatusOK {
		t.Fatalf("response = %d: %s", response.Code, response.Body.String())
	}
	config := fixture.launcher.onlyConfig(t)
	if config.ExtensionsDir == fixture.extensions || !within(filepath.Join(fixture.root, "runtime"), config.ExtensionsDir) {
		t.Fatalf("launcher extensions directory = %q", config.ExtensionsDir)
	}
	copied := filepath.Join(config.ExtensionsDir, "skymythos-session", "package.json")
	if encoded, err := os.ReadFile(copied); err != nil || string(encoded) != `{"name":"skymythos-session"}` {
		t.Fatalf("copied extension = %q, %v", encoded, err)
	}
	metadata := filepath.Join(config.ExtensionsDir, "extensions.json")
	if err := os.WriteFile(metadata, []byte("[]"), 0o600); err != nil {
		t.Fatalf("instance extensions directory is not writable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.extensions, "extensions.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bundled seed was modified: %v", err)
	}
}

func TestHostReusesWritableExtensionsAndPreservesInstalledExtensions(t *testing.T) {
	fixture := newFixture(t)
	binding := runnerv1.SessionBinding{TaskID: "task-reuse", WorkNodeID: "code", Attempt: 1, RuntimeGeneration: 2, WorkDir: filepath.Join(fixture.worktrees, "reuse"), Ownership: "runner", BindingRevision: 1}
	writeBinding(t, fixture.bindings, binding)
	if response := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-reuse/g/2/worknodes/code/attempts/1/", "user-1", "lease-1"); response.Code != http.StatusOK {
		t.Fatalf("first response = %d: %s", response.Code, response.Body.String())
	}
	config := fixture.launcher.onlyConfig(t)
	installed := filepath.Join(config.ExtensionsDir, "user-installed", "package.json")
	if err := os.MkdirAll(filepath.Dir(installed), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte(`{"name":"user-installed"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fixture.host.Close(); err != nil {
		t.Fatal(err)
	}
	launcher := &fakeLauncher{}
	restarted, err := New(Config{BindingRoot: fixture.bindings, RuntimeRoot: filepath.Join(fixture.root, "runtime"), WorktreeRoot: fixture.worktrees, ExtensionsDir: fixture.extensions, Launcher: launcher, InternalToken: "test-internal-ide-token", IdleTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close() })
	if response := serve(t, restarted, "/runtime-ide/w/workspace-1/tasks/task-reuse/g/2/worknodes/code/attempts/1/", "user-1", "lease-2"); response.Code != http.StatusOK {
		t.Fatalf("restarted response = %d: %s", response.Code, response.Body.String())
	}
	if _, err := os.Stat(installed); err != nil {
		t.Fatalf("installed extension was not preserved: %v", err)
	}
}

func TestHostRejectsSymlinkInBundledExtensionsWithoutPublishingPartialDirectory(t *testing.T) {
	fixture := newFixture(t)
	outside := filepath.Join(fixture.root, "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(fixture.extensions, "escape")); err != nil {
		t.Fatal(err)
	}
	binding := runnerv1.SessionBinding{TaskID: "task-symlink", WorkNodeID: "code", Attempt: 1, RuntimeGeneration: 8, WorkDir: filepath.Join(fixture.worktrees, "symlink"), Ownership: "runner", BindingRevision: 1}
	writeBinding(t, fixture.bindings, binding)

	response := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-symlink/g/8/worknodes/code/attempts/1/", "user-1", "lease-1")
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "unsupported entry") {
		t.Fatalf("response = %d: %s", response.Code, response.Body.String())
	}
	if fixture.launcher.count() != 0 {
		t.Fatal("invalid extension seed launched code-server")
	}
	digest := runnerv1.SessionBindingDigest(binding.TaskID, binding.WorkNodeID, binding.Attempt)
	base := filepath.Join(fixture.root, "runtime", fmt.Sprintf("g%d-%s", binding.RuntimeGeneration, digest))
	if _, err := os.Stat(filepath.Join(base, "extensions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial extensions directory was published: %v", err)
	}
	if temporary, err := filepath.Glob(filepath.Join(base, ".extensions-seed-*")); err != nil || len(temporary) != 0 {
		t.Fatalf("temporary extensions directories = %v, %v", temporary, err)
	}
}

func TestHostFailsBeforeLaunchWhenBundledExtensionsAreMissing(t *testing.T) {
	fixture := newFixture(t)
	if err := os.RemoveAll(fixture.extensions); err != nil {
		t.Fatal(err)
	}
	binding := runnerv1.SessionBinding{TaskID: "task-missing-seed", WorkNodeID: "code", Attempt: 1, RuntimeGeneration: 1, WorkDir: filepath.Join(fixture.worktrees, "missing"), Ownership: "runner", BindingRevision: 1}
	writeBinding(t, fixture.bindings, binding)

	response := serve(t, fixture.host, "/runtime-ide/w/workspace-1/tasks/task-missing-seed/g/1/worknodes/code/attempts/1/", "user-1", "lease-1")
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "inspect bundled extensions") {
		t.Fatalf("response = %d: %s", response.Code, response.Body.String())
	}
	if fixture.launcher.count() != 0 {
		t.Fatal("missing extension seed launched code-server")
	}
}

type fixture struct {
	host       *Host
	launcher   *fakeLauncher
	root       string
	bindings   string
	worktrees  string
	extensions string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	bindings := filepath.Join(root, "gateway")
	worktrees := filepath.Join(root, "worktrees")
	extensions := filepath.Join(root, "extensions")
	for _, directory := range []string{bindings, worktrees, extensions} {
		if err := os.MkdirAll(directory, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	launcher := &fakeLauncher{}
	value, err := New(Config{BindingRoot: bindings, RuntimeRoot: filepath.Join(root, "runtime"), WorktreeRoot: worktrees, ExtensionsDir: extensions, Launcher: launcher, InternalToken: "test-internal-ide-token", IdleTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{BindingRoot: bindings, RuntimeRoot: filepath.Join(root, "runtime"), WorktreeRoot: worktrees, ExtensionsDir: extensions, Launcher: launcher}); err == nil {
		t.Fatal("expected New to fail closed when InternalToken is empty")
	}
	t.Cleanup(func() { _ = value.Close() })
	return fixture{host: value, launcher: launcher, root: root, bindings: bindings, worktrees: worktrees, extensions: extensions}
}

func writeBinding(t *testing.T, root string, binding runnerv1.SessionBinding) {
	t.Helper()
	if err := os.MkdirAll(binding.WorkDir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := runnerv1.SessionBindingPath(root, binding.TaskID, binding.WorkNodeID, binding.Attempt)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(binding)
	if err := os.WriteFile(path, encoded, 0o640); err != nil {
		t.Fatal(err)
	}
}

func serve(t *testing.T, handler http.Handler, path, user, lease string) *httptest.ResponseRecorder {
	t.Helper()
	route, err := parseRoute(path)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Host = "console.example"
	request.Header.Set("X-Fusion-Workspace-ID", route.workspaceID)
	request.Header.Set("X-Fusion-Task-ID", route.taskID)
	request.Header.Set("X-Fusion-Runtime-Generation", strconv.Itoa(route.generation))
	request.Header.Set("X-Fusion-Stage-ID", route.workNodeID)
	request.Header.Set("X-Fusion-Attempt", strconv.Itoa(route.attempt))
	request.Header.Set("X-Fusion-User-ID", user)
	request.Header.Set("X-Fusion-Lease-ID", lease)
	request.Header.Set("X-Fusion-IDE-Token", "test-internal-ide-token")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

type fakeLauncher struct {
	mu        sync.Mutex
	processes []*fakeProcess
	configs   []LaunchConfig
}

func (l *fakeLauncher) Launch(_ context.Context, binding runnerv1.SessionBinding, config LaunchConfig) (Process, error) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = fmt.Fprintf(writer, "attempt=%d path=%s prefix=%s host=%s fusion-workspace=%q", binding.Attempt, request.URL.Path, request.Header.Get("X-Forwarded-Prefix"), request.Host, request.Header.Get("X-Fusion-Workspace-ID"))
	}))
	target, _ := url.Parse(server.URL)
	process := &fakeProcess{server: server, target: target, done: make(chan error)}
	l.mu.Lock()
	l.processes = append(l.processes, process)
	l.configs = append(l.configs, config)
	l.mu.Unlock()
	return process, nil
}

func (l *fakeLauncher) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.processes)
}

func (l *fakeLauncher) onlyConfig(t *testing.T) LaunchConfig {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.configs) != 1 {
		t.Fatalf("launch configs = %d, want 1", len(l.configs))
	}
	return l.configs[0]
}

type fakeProcess struct {
	server *httptest.Server
	target *url.URL
	done   chan error
	once   sync.Once
}

func (p *fakeProcess) Transport() http.RoundTripper {
	return roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		clone := request.Clone(request.Context())
		clone.URL.Scheme = p.target.Scheme
		clone.URL.Host = p.target.Host
		return http.DefaultTransport.RoundTrip(clone)
	})
}
func (p *fakeProcess) Stop() error {
	p.once.Do(func() { p.server.Close(); close(p.done) })
	return nil
}
func (p *fakeProcess) Done() <-chan error { return p.done }

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (function roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}
