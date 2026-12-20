package project

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type projectIDEFakeLauncher struct {
	mu      sync.Mutex
	configs []LaunchConfig
}

type projectIDELateLauncher struct {
	started chan struct{}
	release chan struct{}
	process *projectIDEFakeProcess
}

type projectIDEFakeActivity struct {
	mu     sync.Mutex
	begins int
	ends   int
}

func (activity *projectIDEFakeActivity) Begin() func() {
	activity.mu.Lock()
	activity.begins++
	activity.mu.Unlock()
	return func() { activity.mu.Lock(); activity.ends++; activity.mu.Unlock() }
}

func (launcher *projectIDELateLauncher) Launch(context.Context, LaunchConfig) (Process, error) {
	close(launcher.started)
	<-launcher.release
	return launcher.process, nil
}

func (launcher *projectIDEFakeLauncher) Launch(_ context.Context, config LaunchConfig) (Process, error) {
	launcher.mu.Lock()
	launcher.configs = append(launcher.configs, config)
	launcher.mu.Unlock()
	return newProjectIDEFakeProcess(), nil
}

type projectIDEFakeProcess struct {
	done chan error
	once sync.Once
}

func newProjectIDEFakeProcess() *projectIDEFakeProcess {
	return &projectIDEFakeProcess{done: make(chan error)}
}
func (process *projectIDEFakeProcess) Transport() http.RoundTripper {
	return roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader(request.URL.Path)), Request: request}, nil
	})
}
func (process *projectIDEFakeProcess) Stop() error {
	process.once.Do(func() { close(process.done) })
	return nil
}
func (process *projectIDEFakeProcess) Done() <-chan error { return process.done }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (function roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func TestProjectIDEOpenReusesProjectAndIsolatesClients(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	launcher := &projectIDEFakeLauncher{}
	runtimeRoot := projectIDETestDirectory(t)
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, runtimeRoot, projectIDETestDirectory(t), func(_ context.Context, workspaceID, conversationID, _ string) (string, error) {
		if workspaceID != "workspace" || conversationID != "conversation-a" && conversationID != "conversation-b" {
			t.Fatalf("unexpected scope %s/%s", workspaceID, conversationID)
		}
		return root, nil
	}, launcher, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })

	status := projectIDERequest(t, host, http.MethodGet, ProjectIDEPrefix+"workspace/conversations/conversation-a/status", nil)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"status":"stopped"`) {
		t.Fatalf("status: %d %s", status.Code, status.Body.String())
	}
	if len(launcher.configs) != 0 {
		t.Fatal("status must not launch code-server")
	}
	wrongMethod := projectIDERequest(t, host, http.MethodGet, ProjectIDEPrefix+"workspace/conversations/conversation-a/open", nil)
	if wrongMethod.Code != http.StatusMethodNotAllowed || len(launcher.configs) != 0 {
		t.Fatalf("GET open launched IDE: %d launches=%d", wrongMethod.Code, len(launcher.configs))
	}
	unknown := projectIDERequest(t, host, http.MethodGet, ProjectIDEPrefix+"workspace/conversations/conversation-a/unknown", nil)
	if unknown.Code != http.StatusNotFound || len(launcher.configs) != 0 {
		t.Fatalf("unknown route launched IDE: %d launches=%d", unknown.Code, len(launcher.configs))
	}

	openA := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation-a/open", nil)
	openB := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation-b/open", nil)
	if openA.Code != http.StatusCreated || openB.Code != http.StatusCreated {
		t.Fatalf("open: %d/%d %s %s", openA.Code, openB.Code, openA.Body.String(), openB.Body.String())
	}
	if len(launcher.configs) != 1 {
		t.Fatalf("same project launched %d code-server processes", len(launcher.configs))
	}
	if launcher.configs[0].ExtensionsDir != filepath.Join(filepath.Dir(launcher.configs[0].UserDataDir), "extensions") {
		t.Fatal("launcher must use instance-owned writable extensions")
	}
	settingsRaw, err := os.ReadFile(filepath.Join(launcher.configs[0].UserDataDir, "User", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if json.Unmarshal(settingsRaw, &settings) != nil || settings["chat.disableAIFeatures"] != true || settings["workbench.secondarySideBar.defaultVisibility"] != "hidden" || settings["workbench.colorTheme"] != "Default Light Modern" {
		t.Fatalf("embedded IDE settings = %s", settingsRaw)
	}
	var first, second struct{ ClientID, LaunchPath string }
	if json.Unmarshal(openA.Body.Bytes(), &first) != nil || json.Unmarshal(openB.Body.Bytes(), &second) != nil || first.ClientID == "" || first.ClientID == second.ClientID || !strings.Contains(first.LaunchPath, "/editor/") {
		t.Fatalf("invalid clients: %#v %#v", first, second)
	}

	wrong := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation-b/commands", []byte(`{"clientId":"`+first.ClientID+`","type":"captureSelection"}`))
	if wrong.Code != http.StatusNotFound {
		t.Fatalf("cross-conversation client accepted: %d %s", wrong.Code, wrong.Body.String())
	}
	command := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation-a/commands", []byte(`{"clientId":"`+first.ClientID+`","type":"openFile","scope":"project","path":"src/main.go","line":12}`))
	if command.Code != http.StatusAccepted {
		t.Fatalf("command: %d %s", command.Code, command.Body.String())
	}

	control := host.instances[projectIDEKey(7, "workspace", root)].control
	extension := httptest.NewRequest(http.MethodGet, "http://unix/clients/"+first.ClientID+"/commands?after=0", nil)
	extension.Header.Set("X-Fusion-IDE-Control-Token", control.token)
	extensionResponse := httptest.NewRecorder()
	control.server.Handler.ServeHTTP(extensionResponse, extension)
	if extensionResponse.Code != http.StatusOK || !strings.Contains(extensionResponse.Body.String(), `"path":"src/main.go"`) {
		t.Fatalf("extension commands: %d %s", extensionResponse.Code, extensionResponse.Body.String())
	}

	event := httptest.NewRequest(http.MethodPost, "http://unix/clients/"+first.ClientID+"/events", bytes.NewBufferString(`{"type":"selection","scope":"project","path":"src/main.go","startLine":12,"endLine":13,"content":"value","unsaved":true,"dirty":true}`))
	event.Header.Set("X-Fusion-IDE-Control-Token", control.token)
	eventResponse := httptest.NewRecorder()
	control.server.Handler.ServeHTTP(eventResponse, event)
	if eventResponse.Code != http.StatusAccepted {
		t.Fatalf("event: %d %s", eventResponse.Code, eventResponse.Body.String())
	}
	events := projectIDERequest(t, host, http.MethodGet, ProjectIDEPrefix+"workspace/conversations/conversation-a/events?clientId="+first.ClientID+"&after=0", nil)
	if events.Code != http.StatusOK || !strings.Contains(events.Body.String(), `"content":"value"`) || !strings.Contains(events.Body.String(), `"dirty":true`) {
		t.Fatalf("events: %d %s", events.Code, events.Body.String())
	}
}

func TestProjectIDEAuthorizationAndPreviewPortValidation(t *testing.T) {
	launcher := &projectIDEFakeLauncher{}
	projectRoot := filepath.Join(t.TempDir(), "project")
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, projectIDETestDirectory(t), projectIDETestDirectory(t), func(context.Context, string, string, string) (string, error) {
		return projectRoot, nil
	}, launcher, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	request := httptest.NewRequest(http.MethodGet, ProjectIDEPrefix+"workspace/conversations/conversation/status", nil)
	response := httptest.NewRecorder()
	host.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("missing trusted identity: %d", response.Code)
	}
	blocked := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation/previews", []byte(`{"port":8081}`))
	if blocked.Code != http.StatusBadRequest {
		t.Fatalf("infrastructure preview port accepted: %d %s", blocked.Code, blocked.Body.String())
	}
	allowed := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation/previews", []byte(`{"port":3000}`))
	if allowed.Code != http.StatusCreated {
		t.Fatalf("preview registration: %d %s", allowed.Code, allowed.Body.String())
	}
	if len(launcher.configs) != 0 {
		t.Fatal("preview registration must not launch code-server")
	}
}

func TestProjectIDEPreviewTrafficMarksRuntimeActive(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { _, _ = writer.Write([]byte("preview")) }))
	defer upstream.Close()
	parsed, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, rawPort, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatal(err)
	}
	activity := &projectIDEFakeActivity{}
	projectRoot := t.TempDir()
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, projectIDETestDirectory(t), projectIDETestDirectory(t), func(context.Context, string, string, string) (string, error) { return projectRoot, nil }, &projectIDEFakeLauncher{}, activity)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	registered := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation/previews", []byte(fmt.Sprintf(`{"port":%d}`, port)))
	if registered.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", registered.Code, registered.Body.String())
	}
	activity.mu.Lock()
	before := activity.begins
	activity.mu.Unlock()
	if before != 0 {
		t.Fatal("preview registration marked runtime active")
	}
	preview := projectIDERequest(t, host, http.MethodGet, ProjectIDEPrefix+fmt.Sprintf("workspace/conversations/conversation/preview/%d/", port), nil)
	if preview.Code != http.StatusOK || preview.Body.String() != "preview" {
		t.Fatalf("preview: %d %s", preview.Code, preview.Body.String())
	}
	activity.mu.Lock()
	begins, ends := activity.begins, activity.ends
	activity.mu.Unlock()
	if begins != 1 || ends != 1 {
		t.Fatalf("activity begin/end = %d/%d", begins, ends)
	}
}

func TestProjectIDECapacityRejectsThirdProject(t *testing.T) {
	launcher := &projectIDEFakeLauncher{}
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, projectIDETestDirectory(t), projectIDETestDirectory(t), func(_ context.Context, _, conversationID, _ string) (string, error) {
		return filepath.Join(t.TempDir(), conversationID), nil
	}, launcher, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	for _, conversationID := range []string{"conversation-a", "conversation-b"} {
		response := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/"+conversationID+"/open", nil)
		if response.Code != http.StatusCreated {
			t.Fatalf("open %s: %d %s", conversationID, response.Code, response.Body.String())
		}
	}
	host.mu.Lock()
	for _, instance := range host.instances {
		instance.active = 1
	}
	host.mu.Unlock()
	response := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation-c/open", nil)
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("third project capacity: %d %s", response.Code, response.Body.String())
	}
}

func TestProjectIDECloseWaitsForStartupAndStopsLateProcess(t *testing.T) {
	launcher := &projectIDELateLauncher{started: make(chan struct{}), release: make(chan struct{}), process: newProjectIDEFakeProcess()}
	projectRoot := t.TempDir()
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, projectIDETestDirectory(t), projectIDETestDirectory(t), func(context.Context, string, string, string) (string, error) { return projectRoot, nil }, launcher, nil)
	if err != nil {
		t.Fatal(err)
	}
	requestDone := make(chan struct{})
	go func() {
		_ = projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation/open", nil)
		close(requestDone)
	}()
	<-launcher.started
	closeDone := make(chan error, 1)
	go func() { closeDone <- host.Close() }()
	select {
	case <-closeDone:
		t.Fatal("Close returned while launcher still owned a startup")
	case <-time.After(20 * time.Millisecond):
	}
	close(launcher.release)
	if err = <-closeDone; err != nil {
		t.Fatal(err)
	}
	<-requestDone
	select {
	case <-launcher.process.Done():
	default:
		t.Fatal("late process was not stopped")
	}
}

func TestProjectIDESettingsPreserveUserPreferences(t *testing.T) {
	root := t.TempDir()
	state := projectIDEStateTestRoot(t, root)
	if err := state.MkdirAll("data/User", 0o750); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(root, "data", "User", "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"chat.disableAIFeatures":false,"workbench.colorTheme":"User Theme","editor.fontSize":17}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := writeProjectIDESettings(state); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if json.Unmarshal(raw, &settings) != nil || settings["chat.disableAIFeatures"] != true || settings["workbench.colorTheme"] != "User Theme" || settings["editor.fontSize"] != float64(17) {
		t.Fatalf("merged settings = %s", raw)
	}
	termEnv, ok := settings["terminal.integrated.env.linux"].(map[string]any)
	if !ok || termEnv["FUSION_PROCESS_ORIGIN"] != "user" {
		t.Fatalf("merged settings missing FUSION_PROCESS_ORIGIN=user: %s", raw)
	}
}

type projectManagedRootSpy struct {
	mu           sync.Mutex
	pids         []int
	unregistered int
}

func (s *projectManagedRootSpy) RegisterManagedRoot(pid int) func() {
	s.mu.Lock()
	s.pids = append(s.pids, pid)
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.unregistered++
			s.mu.Unlock()
		})
	}
}

func (s *projectManagedRootSpy) Begin() func() { return func() {} }

func TestProjectIDECodeServerLauncherRegistersManagedRootAndHostAutoWires(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	root := projectIDETestDirectory(t)
	command := filepath.Join(root, "code-server")
	script := "#!" + python + "\n" + `import socket,sys,time
path=sys.argv[sys.argv.index('--socket')+1]
s=socket.socket(socket.AF_UNIX)
s.bind(path)
s.listen()
while True:
 time.sleep(1)
`
	if err := os.WriteFile(command, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	registry := &projectManagedRootSpy{}
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, filepath.Join(root, "runtime"), filepath.Join(root, "extensions"), func(context.Context, string, string, string) (string, error) {
		return root, nil
	}, CodeServerLauncher{command: command, startupTimeout: 5 * time.Second}, registry)
	if err != nil {
		t.Fatal(err)
	}
	process, err := host.launcher.Launch(t.Context(), LaunchConfig{
		Root: root, SocketPath: filepath.Join(root, "server.sock"), UserDataDir: filepath.Join(root, "data"), ExtensionsDir: filepath.Join(root, "extensions"),
	})
	if err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	count, unregistered := len(registry.pids), registry.unregistered
	registry.mu.Unlock()
	if count != 1 || registry.pids[0] <= 0 || unregistered != 0 {
		t.Fatalf("registry after launch = (%v, %d)", registry.pids, unregistered)
	}
	if err := process.Stop(); err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	unregistered = registry.unregistered
	registry.mu.Unlock()
	if unregistered != 1 {
		t.Fatalf("unregistered after stop = %d, want 1", unregistered)
	}
	_ = host.Close()
}

func TestCodeServerProjectIDEProcessReusesTransportAndWaitsOnStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	transport := &http.Transport{}
	process := &codeServerProjectIDEProcess{cancel: cancel, done: done, stopped: make(chan struct{}), transport: transport}
	if process.Transport() != process.Transport() {
		t.Fatal("Transport returned a new connection pool")
	}
	go func() { <-ctx.Done(); done <- nil; close(done) }()
	if err := process.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-process.Done():
	default:
		t.Fatal("Stop returned before process completion")
	}
}

func TestProjectIDECodeServerIntegration(t *testing.T) {
	if os.Getenv("FUSION_TEST_CODE_SERVER") != "1" {
		t.Skip("set FUSION_TEST_CODE_SERVER=1 to run the pinned code-server integration")
	}
	command, err := exec.LookPath("code-server")
	if err != nil {
		t.Fatal(err)
	}
	runtimeRoot := projectIDETestDirectory(t)
	projectRoot := filepath.Join(runtimeRoot, "project")
	if err = os.MkdirAll(projectRoot, 0o750); err != nil {
		t.Fatal(err)
	}
	process, err := (CodeServerLauncher{command: command, startupTimeout: 30 * time.Second}).Launch(t.Context(), LaunchConfig{
		Root: projectRoot, SocketPath: filepath.Join(runtimeRoot, "server.sock"), UserDataDir: filepath.Join(runtimeRoot, "data"), ExtensionsDir: filepath.Join(runtimeRoot, "extensions"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Stop() })
	request := httptest.NewRequest(http.MethodGet, "http://code-server/healthz", nil)
	response, err := process.Transport().RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 500 {
		t.Fatalf("code-server health status: %d", response.StatusCode)
	}
	_ = process.Stop()

	// 健康端点成功不保证 code-server 已创建扩展目录；显式准备 Host 的种子，
	// 避免真实进程的延迟初始化使此集成夹具偶发失败。
	if err := os.MkdirAll(filepath.Join(runtimeRoot, "extensions"), 0o750); err != nil {
		t.Fatal(err)
	}
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, filepath.Join(runtimeRoot, "host"), filepath.Join(runtimeRoot, "extensions"), func(context.Context, string, string, string) (string, error) {
		return projectRoot, nil
	}, CodeServerLauncher{command: command, startupTimeout: 30 * time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	opened := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation/open", nil)
	if opened.Code != http.StatusCreated {
		t.Fatalf("open through host: %d %s", opened.Code, opened.Body.String())
	}
	var value struct {
		LaunchPath string `json:"launchPath"`
	}
	if json.Unmarshal(opened.Body.Bytes(), &value) != nil || value.LaunchPath == "" {
		t.Fatalf("missing launch path: %s", opened.Body.String())
	}
	page := projectIDERequest(t, host, http.MethodGet, value.LaunchPath, nil)
	if page.Code < 200 || page.Code >= 500 {
		t.Fatalf("code-server workbench with payload: %d %s", page.Code, page.Body.String())
	}
}

func projectIDETestDirectory(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp("/tmp", "fusion-ide-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	return directory
}

func projectIDERequest(t *testing.T, host http.Handler, method, target string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	request.Header.Set("X-Fusion-Public-Prefix", "/api/v1/chat/project-ide/workspaces/workspace/conversations/conversation-a")
	response := httptest.NewRecorder()
	host.ServeHTTP(response, request)
	return response
}
