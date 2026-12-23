package project

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSessionCloneKeepsRepositoryNameUnderIsolatedParent(t *testing.T) {
	t.Parallel()
	repository := createHTTPGitFixture(t)
	files := http.FileServer(http.Dir(repository))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = strings.Replace(r.URL.Path, "/MyRepo.git", "/fixture.git", 1)
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	for _, parent := range []string{"repo-1111111111111111", "repo-2222222222222222"} {
		directory := parent + "/MyRepo"
		body := `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"` + server.URL + `/MyRepo.git","directory":"` + directory + `"}`
		response := cloneSessionWorkspace(t, handler, body)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "repositories/"+directory) {
			t.Fatalf("clone status=%d body=%s", response.Code, response.Body.String())
		}
		checkout := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", directory, "README.md")
		if _, err := os.Stat(checkout); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSessionCloneRejectsUnsafeParent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	repositories := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories")
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(repositories, "repo-1111111111111111")); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"repo-1111111111111111/MyRepo", "../outside", "repo-1111111111111111/../outside"} {
		body := `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"https://git.example/MyRepo.git","directory":"` + directory + `"}`
		response := cloneSessionWorkspace(t, handler, body)
		if response.Code == http.StatusOK {
			t.Fatalf("unsafe path accepted: %s", directory)
		}
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside modified: %v %v", entries, err)
	}
}

func TestSessionWorkspaceCloneHTTPAndHideGitMetadata(t *testing.T) {
	t.Parallel()
	repository := createHTTPGitFixture(t)
	server := httptest.NewServer(http.FileServer(http.Dir(repository)))
	t.Cleanup(server.Close)
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)

	response := cloneSessionWorkspace(t, handler, `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"`+server.URL+`/fixture.git","branch":"main"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("clone status = %d, body = %s", response.Code, response.Body.String())
	}
	var result sessionCloneResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Path != "repositories/fixture" {
		t.Fatalf("response = %#v, err = %v", result, err)
	}
	checkout := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "fixture")
	content, err := os.ReadFile(filepath.Join(checkout, "README.md"))
	if err != nil || string(content) != "fixture\n" {
		t.Fatalf("checkout content = %q, err = %v", content, err)
	}

	request := authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/files?workspaceId=workspace-1&conversationId=chat-conversation-1&scope=repositories")
	listed := httptest.NewRecorder()
	handler.ServeHTTP(listed, request)
	if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), ".git") || !strings.Contains(listed.Body.String(), "README.md") {
		t.Fatalf("files status = %d, body = %s", listed.Code, listed.Body.String())
	}
}

func TestSessionWorkspaceCloneUsesTransientCredentials(t *testing.T) {
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	t.Setenv("https_proxy", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	repository := createHTTPGitFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("alice:secret-token")) {
			writer.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.FileServer(http.Dir(repository)).ServeHTTP(writer, request)
	}))
	t.Cleanup(server.Close)
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)

	response := cloneSessionWorkspace(t, handler, `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"`+server.URL+`/fixture.git","username":"alice","token":"secret-token"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("clone status = %d, body = %s", response.Code, response.Body.String())
	}
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "fixture")
	config, err := os.ReadFile(filepath.Join(base, ".git", "config"))
	if err != nil || strings.Contains(string(config), "alice") || strings.Contains(string(config), "secret-token") {
		t.Fatalf("credential persisted in config: %q, err = %v", config, err)
	}
	matches, err := filepath.Glob(filepath.Join(root, ".fusion-git-askpass-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("askpass files remain: %v, err = %v", matches, err)
	}
}

func TestSessionWorkspaceCloneRejectsUnsafeInputs(t *testing.T) {
	t.Parallel()
	handler := newSessionWorkspaceHandler(t.TempDir(), "user-1")
	prepareSessionWorkspace(t, handler)
	tests := []string{
		`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"file:///tmp/repo"}`,
		`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"https://user@example.test/repo.git"}`,
		`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"ssh://git:password@example.test/repo.git"}`,
		`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"https://example.test/repo.git?token=secret"}`,
		`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"https://example.test/repo.git#main"}`,
		`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"--upload-pack=evil"}`,
		`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"https://example.test/repo.git","branch":"--config=x"}`,
		`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"https://example.test/repo.git","directory":"../outside"}`,
		`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"ssh://example.test/repo.git","token":"secret"}`,
	}
	for _, body := range tests {
		response := cloneSessionWorkspace(t, handler, body)
		if response.Code != http.StatusBadRequest || response.Body.String() != "{\"code\":\"invalid\"}\n" {
			t.Fatalf("body %s: status = %d, response = %s", body, response.Code, response.Body.String())
		}
	}
}

func TestValidateCloneRemoteAllowsSSHUserWithoutPassword(t *testing.T) {
	t.Parallel()
	for _, remote := range []string{"ssh://git@example.test/team/repo.git", "git@example.test:team/repo.git"} {
		_, kind, name, ok := validateCloneRemote(remote)
		if !ok || kind != "ssh" || name != "repo" {
			t.Fatalf("remote %q: kind=%q name=%q ok=%v", remote, kind, name, ok)
		}
	}
}

func TestCloneEnvironmentRemovesInheritedGitControls(t *testing.T) {
	t.Setenv("GIT_DIR", "/tmp/escape")
	t.Setenv("GIT_CONFIG_GLOBAL", "/tmp/hostile-config")
	t.Setenv("GIT_SSH_COMMAND", "hostile-ssh")
	t.Setenv("SSH_ASKPASS", "/tmp/hostile-askpass")
	environment := cloneEnvironment("alice", "secret-token", "/tmp/safe-askpass")
	joined := "\n" + strings.Join(environment, "\n") + "\n"
	for _, forbidden := range []string{"\nGIT_DIR=", "hostile-config", "hostile-ssh", "hostile-askpass"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("inherited Git control remains: %q", forbidden)
		}
	}
	for _, required := range []string{"\nGIT_CONFIG_GLOBAL=/dev/null\n", "\nGIT_SSH_COMMAND=ssh -oBatchMode=yes -oStrictHostKeyChecking=yes\n", "\nGIT_ASKPASS=/tmp/safe-askpass\n"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("required controlled environment missing: %q", required)
		}
	}
}

func TestConfigureCloneDirectoryUsesInheritedFDOnLinux(t *testing.T) {
	t.Parallel()
	directory, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	command := exec.Command("git", "version")
	configureCloneDirectory(command, directory, "/unsafe/path", "linux")
	expectedDirectory := "/proc/self/fd/" + strconv.FormatUint(uint64(directory.Fd()), 10)
	if command.Dir != expectedDirectory || len(command.ExtraFiles) != 1 || command.ExtraFiles[0] != directory {
		t.Fatalf("command dir = %q, extra files = %#v", command.Dir, command.ExtraFiles)
	}
}

func TestSessionWorkspaceCloneDoesNotOverwriteExistingOrConcurrentTarget(t *testing.T) {
	t.Parallel()
	repository := createHTTPGitFixture(t)
	server := httptest.NewServer(http.FileServer(http.Dir(repository)))
	t.Cleanup(server.Close)
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	body := `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"` + server.URL + `/fixture.git"}`

	responses := make(chan *httptest.ResponseRecorder, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			responses <- cloneSessionWorkspace(t, handler, body)
		}()
	}
	group.Wait()
	close(responses)
	statuses := map[int]int{}
	for response := range responses {
		statuses[response.Code]++
	}
	if statuses[http.StatusOK] != 1 || statuses[http.StatusConflict] != 1 {
		t.Fatalf("statuses = %#v", statuses)
	}

	existing := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "kept")
	if err := os.Mkdir(existing, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existing, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	response := cloneSessionWorkspace(t, handler, strings.Replace(body, `fixture.git"`, `fixture.git","directory":"kept"`, 1))
	if response.Code != http.StatusConflict {
		t.Fatalf("existing status = %d, body = %s", response.Code, response.Body.String())
	}
	if content, err := os.ReadFile(filepath.Join(existing, "keep.txt")); err != nil || string(content) != "keep" {
		t.Fatalf("existing content = %q, err = %v", content, err)
	}
}

func TestSessionWorkspaceCloneFailureCleansOnlyOwnedDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	response := cloneSessionWorkspace(t, handler, `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"http://127.0.0.1:1/missing.git","directory":"failed-clone"}`)
	if response.Code != http.StatusBadGateway || response.Body.String() != "{\"code\":\"network\"}\n" {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	target := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "failed-clone")
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("failed target remains: %v", err)
	}
	repository := createHTTPGitFixture(t)
	server := httptest.NewServer(http.FileServer(http.Dir(repository)))
	t.Cleanup(server.Close)
	retry := cloneSessionWorkspace(t, handler, `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"`+server.URL+`/fixture.git","directory":"failed-clone"}`)
	if retry.Code != http.StatusOK {
		t.Fatalf("retry status = %d, body = %s", retry.Code, retry.Body.String())
	}
}

func TestSessionWorkspaceCloneFailureDoesNotDeleteReplacementDirectory(t *testing.T) {
	t.Parallel()
	requestStarted := make(chan struct{})
	releaseRequest := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		select {
		case <-requestStarted:
		default:
			close(requestStarted)
		}
		<-releaseRequest
		http.Error(writer, "fixture failure", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response <- cloneSessionWorkspace(t, handler, `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1","url":"`+server.URL+`/repo.git","directory":"repo"}`)
	}()
	<-requestStarted
	repositories := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories")
	target := filepath.Join(repositories, "repo")
	moved := filepath.Join(repositories, "moved-owned-repo")
	if err := os.Rename(target, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(target, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	close(releaseRequest)
	result := <-response
	if result.Code == http.StatusOK {
		t.Fatalf("clone unexpectedly succeeded: %s", result.Body.String())
	}
	if content, err := os.ReadFile(filepath.Join(target, "keep.txt")); err != nil || string(content) != "keep" {
		t.Fatalf("replacement was deleted: content=%q err=%v", content, err)
	}
}

func TestClassifyCloneFailure(t *testing.T) {
	t.Parallel()
	for output, expected := range map[string]string{
		"fatal: Authentication failed":                    "authentication",
		"Host key verification failed.":                   "host_key",
		"fatal: unable to access: Could not resolve host": "network",
		"fatal: repository not found":                     "failed",
		"fatal: No space left on device":                  "failed",
	} {
		_, code := classifyCloneFailure(output)
		if code != expected {
			t.Fatalf("output %q: code = %q, want %q", output, code, expected)
		}
	}
}

func createHTTPGitFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	working := filepath.Join(root, "working")
	runGit(t, root, "init", "--initial-branch=main", working)
	if err := os.WriteFile(filepath.Join(working, "README.md"), []byte("fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, working, "add", "README.md")
	runGitEnv(t, working, []string{"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.test", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.test"}, "commit", "-m", "fixture")
	bare := filepath.Join(root, "fixture.git")
	runGit(t, root, "clone", "--bare", working, bare)
	runGit(t, bare, "update-server-info")
	return root
}

func runGit(t *testing.T, directory string, args ...string) { runGitEnv(t, directory, nil, args...) }

func runGitEnv(t *testing.T, directory string, environment []string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Env = append(os.Environ(), environment...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, output)
	}
}

func cloneSessionWorkspace(t *testing.T, handler http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/clone", jsonBody(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestCloneCancellationTerminatesTransportChildren(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	// 子进程共享 stdout；只杀 shell 时，CombinedOutput 会一直等到 sleep 结束。
	command := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 30 & wait")
	configureCloneCancellation(command)
	started := time.Now()
	if _, err := command.CombinedOutput(); err == nil {
		t.Fatal("cancelled command unexpectedly succeeded")
	}
	if ctx.Err() == nil || time.Since(started) >= 2*time.Second {
		t.Fatal("transport child survived cancellation and held the output pipe")
	}
}
