package managed

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestPrepareTaskWorktreeReusesIsolatedCheckout(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "repository")
	node := filepath.Join(root, "worknodes", "verify")
	fixture := "fixture.txt"
	git := func(args ...string) {
		t.Helper()
		if output, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	git("init", repo)
	writeTaskWorktreeFile(t, filepath.Join(repo, fixture), "from Task checkout")
	git("-C", repo, "add", fixture)
	git("-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "fixture")

	server := httptest.NewServer(http.HandlerFunc(runTaskWorktreeGit))
	defer server.Close()
	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	governor := NewGitGovernor(client, e2bclient.EnvdTarget{DirectURL: server.URL}, nil)
	if err := governor.prepareTaskWorktree(t.Context(), repo, node); err != nil {
		t.Fatal(err)
	}
	assertTaskWorktreeFile(t, filepath.Join(node, fixture), "from Task checkout")
	writeTaskWorktreeFile(t, filepath.Join(node, fixture), "uncommitted node edit")
	if err := governor.prepareTaskWorktree(t.Context(), repo, node); err != nil {
		t.Fatal(err)
	}
	assertTaskWorktreeFile(t, filepath.Join(node, fixture), "uncommitted node edit")
	assertTaskWorktreeFile(t, filepath.Join(repo, fixture), "from Task checkout")
	if err := governor.prepareTaskWorktree(t.Context(), repo, filepath.Join(root, "outside")); !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("outside workspace: %v", err)
	}
}

func runTaskWorktreeGit(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	var request e2bclient.StartProcessRequest
	if err != nil || len(raw) < 5 || json.Unmarshal(raw[5:], &request) != nil || request.Process.Cmd != "git" {
		http.Error(w, "invalid test Git request", http.StatusBadRequest)
		return
	}
	cmd := exec.CommandContext(r.Context(), "git", request.Process.Args...)
	cmd.Dir = request.Process.Cwd
	out, err := cmd.Output()
	exitCode := 0
	w.Header().Set("Content-Type", "application/connect+json")
	if err != nil {
		exitCode = 1
		sendTaskWorktreeEvent(w, map[string]any{"data": map[string]any{"stderr": []byte(err.Error())}})
	}
	if len(out) > 0 {
		sendTaskWorktreeEvent(w, map[string]any{"data": map[string]any{"stdout": out}})
	}
	sendTaskWorktreeEvent(w, map[string]any{"end": map[string]any{"exitCode": exitCode, "exited": true}})
}

func sendTaskWorktreeEvent(w http.ResponseWriter, event map[string]any) {
	raw, _ := json.Marshal(map[string]any{"event": event})
	frame, _ := e2bclient.EncodeConnectFrame(0, raw)
	_, _ = w.Write(frame)
}

func writeTaskWorktreeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertTaskWorktreeFile(t *testing.T, name, content string) {
	t.Helper()
	actual, err := os.ReadFile(name)
	if err != nil || string(actual) != content {
		t.Fatalf("read %s: %q, %v", name, actual, err)
	}
}
