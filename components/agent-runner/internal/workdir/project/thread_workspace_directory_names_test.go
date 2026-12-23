package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestThreadWorkspacePreservesGitHubAndAliasedDirectories(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-1111111111111111/.github", "repo-2222222222222222/-Repo", "repo-3333333333333333/_Repo")
	thread := preparedThread(t, workspace, seed)
	for _, repository := range thread.Repositories {
		if repository.Name != filepath.Base(repository.Path) || repository.WorktreePath != filepath.Join(thread.RootPath, "repositories", repository.Path) {
			t.Fatalf("thread changed repository name: %+v", repository)
		}
		content, err := os.ReadFile(filepath.Join(repository.WorktreePath, "hello.txt"))
		if err != nil || string(content) != "original\n" {
			t.Fatalf("thread checkout content=%q err=%v", content, err)
		}
	}
	replayed := preparedThread(t, NewThreadWorkspace(workspace.root), thread)
	if replayed.Repositories[0].WorktreePath != thread.Repositories[0].WorktreePath {
		t.Fatal("thread replay moved checkout")
	}
}
