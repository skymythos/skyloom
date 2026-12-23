package project

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectRepositoryListReadsGitMetadataWithTrackedSymlinks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	projectRoot := filepath.Join(root, "projects", "workspace-1", "project-1")
	repository := filepath.Join(projectRoot, "repositories", "repo-a")
	branch, head := createTrackedSymlinkRepository(t, repository)
	handler := NewProjectSessionWorkspaceHandler(root, "user-1", func(_ context.Context, _, _, _ string) (string, error) {
		return projectRoot, nil
	})
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&projectId=project-1")
	if response.Code != http.StatusOK {
		t.Fatalf("project repository list = %d: %s", response.Code, response.Body.String())
	}
	var result sessionRepositoriesResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Repositories) != 1 {
		t.Fatalf("repositories = %+v", result.Repositories)
	}
	got := result.Repositories[0]
	if got.Path != "repo-a" || got.Name != "repo-a" || got.Branch != branch || got.Head != head {
		t.Fatalf("repository metadata = %+v", got)
	}
	assertTrackedRepositorySymlink(t, repository)

	// 列表只读取元数据时，Git 元数据中的符号链接仍须拒绝。
	headFile := filepath.Join(repository, ".git", "HEAD")
	if err := os.Remove(headFile); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "HEAD")
	if err := os.WriteFile(outside, []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, headFile); err != nil {
		t.Fatal(err)
	}
	response = serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&projectId=project-1")
	if response.Code == http.StatusOK {
		t.Fatalf("repository with symlinked Git metadata was accepted: %s", response.Body.String())
	}
}

func TestSessionRepositoryListSharesMetadataOnlySymlinkDiscovery(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "repo-a")
	branch, head := createTrackedSymlinkRepository(t, repository)
	handler := newSessionWorkspaceHandler(root, "user-1")
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
	if response.Code != http.StatusOK {
		t.Fatalf("session repository list = %d: %s", response.Code, response.Body.String())
	}
	var result sessionRepositoriesResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Repositories) != 1 || result.Repositories[0].Path != "repo-a" || result.Repositories[0].Branch != branch || result.Repositories[0].Head != head {
		t.Fatalf("repositories = %+v", result.Repositories)
	}
	assertTrackedRepositorySymlink(t, repository)
}

func createTrackedSymlinkRepository(t *testing.T, repository string) (string, string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repository, ".agents", "skills", "foo"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, repository, "AGENTS.md", "agent guidance\n")
	writeRepoFile(t, filepath.Join(repository, ".agents", "skills", "foo"), "SKILL.md", "skill content\n")
	writeRepoFile(t, repository, "ordinary.txt", "tracked file\n")
	if err := os.Symlink("AGENTS.md", filepath.Join(repository, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repository, ".claude", "skills"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../.agents/skills/foo", filepath.Join(repository, ".claude", "skills", "foo")); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "init", "--initial-branch=main")
	runGit(t, repository, "config", "user.name", "Test")
	runGit(t, repository, "config", "user.email", "test@example.invalid")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "tracked symlinks")
	branch, err := execGitOutput(repository, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	head, err := execGitOutput(repository, "rev-parse", "--verify", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return branch, head
}

func assertTrackedRepositorySymlink(t *testing.T, repository string) {
	t.Helper()
	for name, target := range map[string]string{"CLAUDE.md": "AGENTS.md", filepath.Join(".claude", "skills", "foo"): "../../.agents/skills/foo"} {
		actual, err := os.Readlink(filepath.Join(repository, name))
		if err != nil || actual != target {
			t.Fatalf("symlink %s = %q, %v", name, actual, err)
		}
	}
	info, err := os.Stat(filepath.Join(repository, ".claude", "skills", "foo"))
	if err != nil || !info.IsDir() {
		t.Fatalf("skill symlink target is not a directory: %v", err)
	}
	for name, expected := range map[string]string{"AGENTS.md": "agent guidance\n", filepath.Join(".agents", "skills", "foo", "SKILL.md"): "skill content\n", "ordinary.txt": "tracked file\n"} {
		actual, err := os.ReadFile(filepath.Join(repository, name))
		if err != nil || string(actual) != expected {
			t.Fatalf("target %s = %q, %v", name, actual, err)
		}
	}
}

func execGitOutput(directory string, args ...string) (string, error) {
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.Output()
	return strings.TrimSpace(string(output)), err
}
