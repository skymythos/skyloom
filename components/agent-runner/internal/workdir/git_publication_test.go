package sandboxprovider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishUsesTaskBranchWhileSourceRemainsOnBaseBranch(t *testing.T) {
	repository := filepath.Join(t.TempDir(), "source")
	runGit(t, "", "init", "-b", "develop", repository)
	if err := os.WriteFile(filepath.Join(repository, "code.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", ".")
	runGit(t, repository, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "base")
	base := strings.TrimSpace(runGit(t, repository, "rev-parse", "develop"))
	remote := filepath.Join(t.TempDir(), "remote.git")
	runGit(t, "", "clone", "--bare", repository, remote)
	runGit(t, repository, "remote", "add", "origin", "https://github.example/team/repo.git")
	runGit(t, repository, "remote", "set-url", "--push", "origin", remote)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload["head"] != "fusion/task-publish" || payload["base"] != "develop" {
			t.Errorf("unexpected PR branches: %#v", payload)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number":1,"html_url":"https://github.example/team/repo/pull/1"}`))
	}))
	defer server.Close()
	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: t.TempDir(), Repository: repository, GitHubAPIBaseURL: server.URL})
	sandbox, err := provider.Prepare(t.Context(), Request{TaskID: "task-publish", BaseBranch: "develop", BaseRevision: base})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Prepare(t.Context(), Request{TaskID: "task-drift", BaseBranch: "develop", BaseRevision: strings.Repeat("a", 40)}); err == nil {
		t.Fatal("branch must match the frozen base revision")
	}
	if _, err := provider.Publish(t.Context(), sandbox, PublishRequest{TaskID: sandbox.TaskID, BaseBranch: "develop", Token: "fixture", Provider: "github"}); err == nil || !strings.Contains(err.Error(), "non-empty diff") {
		t.Fatalf("empty task branch must not publish: %v", err)
	}
	attempt := AttemptRequest{WorkNodeID: "implement", AttemptID: "attempt-1"}
	workDir, err := provider.PrepareAttempt(t.Context(), sandbox, attempt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "code.txt"), []byte("delivered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := provider.PromoteAttempt(t.Context(), sandbox, attempt, workDir); err != nil {
		t.Fatal(err)
	}
	revision := strings.TrimSpace(runGit(t, repository, "rev-parse", "fusion/task-publish"))
	for _, finalRevision := range []string{"", revision} {
		result, err := provider.Publish(t.Context(), sandbox, PublishRequest{TaskID: sandbox.TaskID, BaseBranch: "develop", FinalRevision: finalRevision, Token: "fixture", Provider: "github", Title: "Delivery"})
		if err != nil || result.Number != 1 {
			t.Fatalf("publish finalRevision=%q: result=%+v err=%v", finalRevision, result, err)
		}
	}
	if got := strings.TrimSpace(runGit(t, remote, "rev-parse", "fusion/task-publish")); got != revision {
		t.Fatalf("pushed revision=%s want=%s", got, revision)
	}
	if got := strings.TrimSpace(runGit(t, repository, "rev-parse", "HEAD")); got != base {
		t.Fatalf("source base changed: %s", got)
	}
	if _, err := provider.Publish(t.Context(), sandbox, PublishRequest{TaskID: sandbox.TaskID, BaseBranch: "develop", FinalRevision: base, Token: "fixture", Provider: "github"}); err == nil {
		t.Fatal("stale final revision must not publish")
	}
}
