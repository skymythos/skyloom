package project

import (
	"context"
	"encoding/json"
	"io"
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

func TestCloneProgressParserChunksAndRejectsUntrustedText(t *testing.T) {
	t.Parallel()
	entry := &activeCloneProgress{value: sessionCloneProgress{Stage: "connecting"}}
	parser := newCloneProgressParser(entry)
	for _, chunk := range []string{"remote: Count", "ing objects:  42% (4/9)\r", "remote: secret-token: 99%\n", "Receiving objects: -1% (1/1)\r", "Receiving objects: 101% (1/1)\r", "Receiving objects: 7", "5% (3/4)\r"} {
		_, _ = parser.Write([]byte(chunk))
	}
	if entry.value.Stage != "receiving" || entry.value.Percent == nil || *entry.value.Percent != 75 {
		t.Fatalf("progress = %#v", entry.value)
	}
	_, _ = parser.Write([]byte("Receiving objects: 101% (1/1)\rReceiving objects: -1% (1/1)\rReceiving objects: bogus\r"))
	if entry.value.Stage != "receiving" || *entry.value.Percent != 75 {
		t.Fatalf("invalid percentages changed progress: %#v", entry.value)
	}
	if strings.Contains(entry.value.Stage, "secret") {
		t.Fatal("remote text leaked into stage")
	}
	_, _ = parser.Write([]byte("remote: " + strings.Repeat("x", maxCloneProgressLine) + "Counting objects: 99%\r"))
	if entry.value.Stage != "receiving" || *entry.value.Percent != 75 {
		t.Fatalf("oversize line changed progress: %#v", entry.value)
	}
	_, _ = parser.Write([]byte("Enumerating objects: 3, done.\n"))
	if entry.value.Stage != "enumerating" || entry.value.Percent != nil {
		t.Fatalf("enumerating progress = %#v", entry.value)
	}
	_, _ = parser.Write([]byte("Updating files: 85% (85/100)\r"))
	if entry.value.Stage != "checkout" || entry.value.Percent == nil || *entry.value.Percent != 85 {
		t.Fatalf("checkout progress = %#v", entry.value)
	}
}

func TestLimitedCloneOutputRetainsFatalAfterLongProgress(t *testing.T) {
	t.Parallel()
	var output limitedCloneOutput
	for range 1000 {
		_, _ = output.Write([]byte("Receiving objects: 42% (42/100)\r"))
	}
	_, _ = output.Write([]byte(strings.Repeat("x", 70<<10)))
	_, _ = output.Write([]byte("\nfatal: Authentication failed\n"))
	if got := output.String(); len(got) > 64<<10 || !strings.HasSuffix(got, "fatal: Authentication failed\n") {
		t.Fatalf("retained output len=%d, suffix=%q", len(got), got[len(got)-min(len(got), 40):])
	}
	if _, code := classifyCloneFailure(output.String()); code != "authentication" {
		t.Fatalf("failure classification = %q", code)
	}
}

func TestCloneProgressScopeAndOwnedDirectory(t *testing.T) {
	t.Parallel()
	rootPath := t.TempDir()
	if err := os.Mkdir(filepath.Join(rootPath, "repo"), 0o750); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	info, err := root.Lstat("repo")
	if err != nil {
		t.Fatal(err)
	}
	var registry cloneProgressRegistry
	entry := registry.begin("job-1", "workspace-1", "conversation-1", "", "repo", info)
	if entry == nil || registry.begin("job-1", "workspace-1", "conversation-1", "", "repo", info) != nil {
		t.Fatal("registration or duplicate ID handling failed")
	}
	if values, _ := registry.snapshot(root, "workspace-1", "conversation-2", ""); len(values) != 0 {
		t.Fatalf("other conversation can read progress: %#v", values)
	}
	if values, _ := registry.snapshot(root, "workspace-1", "", "project-1"); len(values) != 0 {
		t.Fatalf("other project can read progress: %#v", values)
	}
	if values, directories := registry.snapshot(root, "workspace-1", "conversation-1", ""); len(values) != 1 || values[0].Stage != "connecting" || values[0].Percent != nil || len(directories) != 1 {
		t.Fatalf("same scope progress = %#v, directories = %#v", values, directories)
	} else if len(values[0].Lines) != 1 || values[0].Lines[0].Stage != "connecting" || values[0].Lines[0].Text != "Cloning into 'repo'..." {
		t.Fatalf("initial lines = %#v", values[0].Lines)
	}
	if err := os.Rename(filepath.Join(rootPath, "repo"), filepath.Join(rootPath, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(rootPath, "repo"), 0o750); err != nil {
		t.Fatal(err)
	}
	if values, _ := registry.snapshot(root, "workspace-1", "conversation-1", ""); len(values) != 0 {
		t.Fatalf("replacement directory exposed progress: %#v", values)
	}
	registry.end("job-1", entry)
	if values, _ := registry.snapshot(root, "workspace-1", "conversation-1", ""); len(values) != 0 {
		t.Fatalf("finished progress remains: %#v", values)
	}
}

func TestCloneProgressRegistryBounded(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	var registry cloneProgressRegistry
	for id := range maxActiveCloneProgress {
		if registry.begin(strconv.Itoa(id), "w", "c", "", "repo", info) == nil {
			t.Fatalf("entry %d was rejected early", id)
		}
	}
	if registry.begin("overflow", "w", "c", "", "repo", info) != nil {
		t.Fatal("registry exceeded activity bound")
	}
}

func TestSessionWorkspaceCloneInvalidIDAndFailureCleanup(t *testing.T) {
	t.Parallel()
	handler := newSessionWorkspaceHandler(t.TempDir(), "user-1")
	prepareSessionWorkspace(t, handler)
	body := `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"http://127.0.0.1:1/missing.git"}`
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/clone?cloneId=../bad")
	request.Body = io.NopCloser(jsonBody(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid id status = %d", response.Code)
	}
	request = authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/clone?cloneId=job-failed")
	request.Body = io.NopCloser(jsonBody(body))
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code == http.StatusOK {
		t.Fatal("failed clone succeeded")
	}
	request = authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var listed sessionRepositoriesResponse
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &listed) != nil || len(listed.CloneProgress) != 0 {
		t.Fatalf("failed clone progress remained: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestCloneProgressVisibleDuringHTTPCloneAndRemovedAfterSuccess(t *testing.T) {
	t.Parallel()
	repository := createHTTPGitFixture(t)
	requested := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/info/refs") {
			select {
			case <-requested:
			default:
				close(requested)
			}
			<-release
		}
		http.FileServer(http.Dir(repository)).ServeHTTP(writer, request)
	}))
	t.Cleanup(server.Close)
	handler := newSessionWorkspaceHandler(t.TempDir(), "user-1")
	prepareSessionWorkspace(t, handler)
	cloneResult := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/clone?cloneId=job-1")
		request.Body = io.NopCloser(jsonBody(`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"` + server.URL + `/fixture.git"}`))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		cloneResult <- response
	}()
	<-requested
	list := func() sessionRepositoriesResponse {
		request := authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("list status = %d, body = %s", response.Code, response.Body.String())
		}
		var value sessionRepositoriesResponse
		if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	active := list()
	if len(active.CloneProgress) != 1 || active.CloneProgress[0].ID != "job-1" || active.CloneProgress[0].Stage != "connecting" {
		t.Fatalf("active progress = %#v", active.CloneProgress)
	}
	close(release)
	if result := <-cloneResult; result.Code != http.StatusOK {
		t.Fatalf("clone status = %d, body = %s", result.Code, result.Body.String())
	}
	if complete := list(); len(complete.CloneProgress) != 0 || len(complete.Repositories) != 1 {
		t.Fatalf("completed list = %#v", complete)
	}
}

// 用真实 Git 的 stderr 驱动同一解析器，在它输出数字百分比时暂停子进程，验证活动快照。
// 此测试覆盖 Git 输出格式和进度内存合同；HTTP handler 作用域及生命周期由上面的测试覆盖。
func TestCloneProgressFromRealGitWhileProcessRuns(t *testing.T) {
	t.Parallel()
	repository := createHTTPGitFixture(t)
	bare := filepath.Join(repository, "fixture.git")
	target := filepath.Join(t.TempDir(), "checkout")
	rootPath := t.TempDir()
	if err := os.Mkdir(filepath.Join(rootPath, "repo"), 0o750); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	info, err := root.Lstat("repo")
	if err != nil {
		t.Fatal(err)
	}
	var registry cloneProgressRegistry
	entry := registry.begin("job-real-git", "workspace-1", "conversation-1", "", "repo", info)
	defer registry.end("job-real-git", entry)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	remote := (&url.URL{Scheme: "file", Path: bare}).String()
	command := exec.CommandContext(ctx, "git", "clone", "--progress", "--no-local", remote, target)
	var output limitedCloneOutput
	progressSeen := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	command.Stderr = &pauseOnNumericProgress{
		writer: &cloneProgressWriter{output: &output, parser: newCloneProgressParser(entry)},
		entry:  entry, seen: progressSeen, release: release,
	}
	command.Stdout = io.Discard
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- command.Wait() }()
	select {
	case <-progressSeen:
		values, _ := registry.snapshot(root, "workspace-1", "conversation-1", "")
		if len(values) != 1 || values[0].Percent == nil || *values[0].Percent < 0 || *values[0].Percent > 100 {
			t.Fatalf("real Git progress = %#v; stderr tail = %q", values, output.String())
		}
		if len(values[0].Lines) < 2 || values[0].Lines[0].Text != "Cloning into 'repo'..." || !values[0].Lines[0].Done {
			t.Fatalf("real Git lines = %#v; stderr tail = %q", values[0].Lines, output.String())
		}
		lastLine := values[0].Lines[len(values[0].Lines)-1]
		if _, err := time.Parse(time.RFC3339, lastLine.UpdatedAt); err != nil || lastLine.Text == "" {
			t.Fatalf("real Git active line = %#v, err = %v", lastLine, err)
		}
	case err := <-waited:
		t.Fatalf("Git ended before numeric progress: %v; stderr tail = %q", err, output.String())
	case <-ctx.Done():
		t.Fatalf("Git produced no numeric progress: %v; stderr tail = %q", ctx.Err(), output.String())
	}
	releaseOnce.Do(func() { close(release) })
	if err := <-waited; err != nil {
		t.Fatalf("real Git clone failed: %v; stderr tail = %q", err, output.String())
	}
	registry.end("job-real-git", entry)
	if values, _ := registry.snapshot(root, "workspace-1", "conversation-1", ""); len(values) != 0 {
		t.Fatalf("finished Git progress remains: %#v", values)
	}
}

type pauseOnNumericProgress struct {
	writer  io.Writer
	entry   *activeCloneProgress
	seen    chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (writer *pauseOnNumericProgress) Write(chunk []byte) (int, error) {
	n, err := writer.writer.Write(chunk)
	writer.entry.mu.Lock()
	hasPercent := writer.entry.value.Percent != nil
	writer.entry.mu.Unlock()
	if hasPercent {
		writer.once.Do(func() {
			close(writer.seen)
			<-writer.release
		})
	}
	return n, err
}

func TestCloneProgressParserStageLinesAndTrimming(t *testing.T) {
	t.Parallel()
	entry := &activeCloneProgress{
		value: sessionCloneProgress{
			Stage: "connecting",
			Lines: []sessionCloneProgressLine{formatInitialCloningLine("repo-0123456789abcdef/fusion-harness", "2026-11-15T14:00:00Z")},
		},
	}
	parser := newCloneProgressParser(entry)
	stream := strings.Join([]string{
		"remote: Enumerating objects: 14",
		"remote: Enumerating objects: 14, done.",
		"remote: Counting objects:  50% (7/14)\x1b[K  ",
		"remote: Counting objects: 100% (14/14), done.\t\x1b[K",
		"Receiving objects:   9% (180/2031), 512 bytes | 1.20 KiB/s\x1b[K",
		"Receiving objects:  73% (1482/2031), 28.40 MiB | 12.10 MiB/s",
		"Receiving objects:  73% (1482/2031), 28.40 MiB | 12.10 MiB/s",
		"Receiving objects: 100% (2031/2031), 39.12 MiB | 15.30 MiB/s, done.",
		"Resolving deltas: 100% (980/980), done.",
		"Updating files:  45% (90/200)",
	}, "\r") + "\n"
	_, _ = parser.Write([]byte(stream))
	for _, rejected := range []string{
		"Receiving objects:  42% (1/2); rm -rf /\r",
		"remote: Enumerating objects: 10, <script>alert(1)</script>\r",
		"\x1b[31mReceiving objects: 10%\r",
		"Receiving objects: 42% (" + strings.Repeat("9", 25) + "/100)\r",
		"Counting objects: 101% (1/1)\r",
	} {
		_, _ = parser.Write([]byte(rejected))
	}
	got := entry.value
	if got.Stage != "checkout" || got.Percent == nil || *got.Percent != 45 {
		t.Fatalf("final stage/percent = %#v", got)
	}
	wantTexts := []string{
		"Cloning into 'fusion-harness'...",
		"remote: Enumerating objects: 14, done.",
		"remote: Counting objects: 100% (14/14), done.",
		"Receiving objects: 100% (2031/2031), 39.12 MiB | 15.30 MiB/s, done.",
		"Resolving deltas: 100% (980/980), done.",
		"Updating files:  45% (90/200)",
	}
	if len(got.Lines) != len(wantTexts) {
		t.Fatalf("len(Lines) = %d, want %d: %#v", len(got.Lines), len(wantTexts), got.Lines)
	}
	for index, want := range wantTexts {
		line := got.Lines[index]
		if line.Text != want {
			t.Fatalf("Lines[%d].Text = %q, want %q", index, line.Text, want)
		}
		if _, err := time.Parse(time.RFC3339, line.UpdatedAt); err != nil {
			t.Fatalf("Lines[%d].UpdatedAt = %q, err = %v", index, line.UpdatedAt, err)
		}
		wantDone := index < len(wantTexts)-1
		if line.Done != wantDone {
			t.Fatalf("Lines[%d].Done = %v, want %v", index, line.Done, wantDone)
		}
	}
}

func TestCloneProgressSnapshotDeepCopyAndLeafSanitization(t *testing.T) {
	t.Parallel()
	if got := safeCloneLeafDirectory("."); got != "repository" {
		t.Fatalf("safeCloneLeafDirectory(.) = %q", got)
	}
	if got := safeCloneLeafDirectory("repo-0123456789abcdef/weird$name;leaf"); got != "weirdnameleaf" {
		t.Fatalf("safeCloneLeafDirectory(weird) = %q", got)
	}
	percent := 50
	copied := cloneProgressSnapshotValue(sessionCloneProgress{
		ID:      "job-1",
		Path:    "repositories/app",
		Stage:   "receiving",
		Percent: &percent,
		Lines:   []sessionCloneProgressLine{{Stage: "receiving", Text: "Receiving objects:  50%", Percent: &percent, UpdatedAt: "2026-11-15T14:00:00Z"}},
	})
	percent = 99
	*copied.Percent = 10
	*copied.Lines[0].Percent = 20
	if *copied.Percent != 10 || *copied.Lines[0].Percent != 20 {
		t.Fatalf("unexpected mutated copy: %#v", copied)
	}
}
