package project

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestSessionRepositoryReviewUsesFinalWorkingTree(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "repo")
	writeRepoFile(t, repository, "modified.txt", "base\n")
	writeRepoFile(t, repository, "deleted.txt", "gone\n")
	writeRepoFile(t, repository, "old name.txt", "rename\n")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "base")
	writeRepoFile(t, repository, "staged.txt", "staged\n")
	runGit(t, repository, "add", "staged.txt")
	runGit(t, repository, "mv", "old name.txt", "new name.txt")
	runGit(t, repository, "rm", "deleted.txt")
	writeRepoFile(t, repository, "modified.txt", "worktree\n")
	writeRepoFile(t, repository, "odd name\nfile.txt", "odd\n")

	handler := newSessionWorkspaceHandler(root, "user-1")
	list := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
	var repositories sessionRepositoriesResponse
	decodeRepositoryResponse(t, list, &repositories)
	if len(repositories.Repositories) != 1 || repositories.Repositories[0].Path != "repo" || repositories.Repositories[0].Head == "" {
		t.Fatalf("repositories = %#v", repositories)
	}

	changesResponse := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-changes?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=repo")
	var changes sessionRepositoryChangesResponse
	decodeRepositoryResponse(t, changesResponse, &changes)
	statuses := map[string]sessionRepositoryFile{}
	for _, file := range changes.Files {
		statuses[file.Path] = file
	}
	for name, status := range map[string]string{"modified.txt": "modified", "deleted.txt": "deleted", "staged.txt": "added", "new name.txt": "renamed", "odd name\nfile.txt": "untracked"} {
		if statuses[name].Status != status {
			t.Errorf("%q status = %#v", name, statuses[name])
		}
	}
	if statuses["new name.txt"].OldPath != "old name.txt" {
		t.Fatalf("rename = %#v", statuses["new name.txt"])
	}

	diffResponse := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-diff?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=repo&path=modified.txt")
	var diff sessionRepositoryDiffResponse
	decodeRepositoryResponse(t, diffResponse, &diff)
	if diff.Original != "base\n" || diff.Modified != "worktree\n" || diff.Binary || diff.Truncated {
		t.Fatalf("diff = %#v", diff)
	}
}

func TestSessionRepositoryReviewSupportsUnbornAndRejectsEscapes(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "empty")
	writeRepoFile(t, repository, "first.txt", "first\n")
	outside := t.TempDir()
	runGit(t, outside, "init")
	gitFile := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "escaped")
	if err := os.MkdirAll(gitFile, 0o750); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, gitFile, ".git", "gitdir: "+filepath.Join(outside, ".git")+"\n")
	if err := os.Symlink(outside, filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", "linked")); err != nil {
		t.Fatal(err)
	}

	marker := filepath.Join(t.TempDir(), "executed")
	hook := filepath.Join(t.TempDir(), "fsmonitor.sh")
	writeRepoFile(t, filepath.Dir(hook), filepath.Base(hook), "#!/bin/sh\ntouch \""+marker+"\"\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "config", "core.fsmonitor", hook)

	handler := newSessionWorkspaceHandler(root, "user-1")
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
	if response.Code == http.StatusOK {
		t.Fatalf("unsupported gitfile was reported as a successful repository list: %s", response.Body.String())
	}
	changesResponse := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-changes?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=empty")
	var changes sessionRepositoryChangesResponse
	decodeRepositoryResponse(t, changesResponse, &changes)
	if len(changes.Files) != 1 || changes.Files[0].Path != "first.txt" || changes.Files[0].Status != "untracked" {
		t.Fatalf("changes = %#v", changes)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("configured external fsmonitor executed")
	}
	for _, unsafe := range []string{"../empty", "linked", "escaped"} {
		got := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-changes?workspaceId=workspace-1&conversationId=chat-conversation-1&repository="+unsafe)
		if got.Code == http.StatusOK {
			t.Fatalf("unsafe repository %q accepted", unsafe)
		}
	}
}

func TestSessionRepositoryReviewCollapsesIndexIntoWorkingTreeAndMarksBinaryLarge(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "repo")
	writeRepoFile(t, repository, "restored.txt", "head\n")
	writeRepoFile(t, repository, "recreated.txt", "same\n")
	writeRepoFile(t, repository, "binary.dat", "plain\n")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "base")
	writeRepoFile(t, repository, "restored.txt", "staged\n")
	runGit(t, repository, "add", "restored.txt")
	writeRepoFile(t, repository, "restored.txt", "head\n")
	runGit(t, repository, "rm", "recreated.txt")
	writeRepoFile(t, repository, "recreated.txt", "same\n")
	writeRepoFile(t, repository, "vanished.txt", "staged\n")
	runGit(t, repository, "add", "vanished.txt")
	if err := os.Remove(filepath.Join(repository, "vanished.txt")); err != nil {
		t.Fatal(err)
	}
	large := append([]byte{0}, []byte(strings.Repeat("x", maxRepositoryBlob+32))...)
	if err := os.WriteFile(filepath.Join(repository, "binary.dat"), large, 0o640); err != nil {
		t.Fatal(err)
	}

	handler := newSessionWorkspaceHandler(root, "user-1")
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-changes?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=repo")
	var changes sessionRepositoryChangesResponse
	decodeRepositoryResponse(t, response, &changes)
	if len(changes.Files) != 1 || changes.Files[0].Path != "binary.dat" || changes.Files[0].Status != "modified" {
		t.Fatalf("final changes = %#v", changes.Files)
	}
	diffResponse := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-diff?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=repo&path=binary.dat")
	var diff sessionRepositoryDiffResponse
	decodeRepositoryResponse(t, diffResponse, &diff)
	if !diff.Binary || !diff.Truncated || diff.Original != "plain\n" || diff.Modified != "" {
		t.Fatalf("binary diff = %#v", diff)
	}
}

func TestSessionRepositoryDiffRejectsFIFOWithoutBlocking(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "repo")
	writeRepoFile(t, repository, "pipe", "regular\n")
	runGit(t, repository, "add", "pipe")
	runGit(t, repository, "commit", "-m", "base")
	if err := os.Remove(filepath.Join(repository, "pipe")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(repository, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := newSessionWorkspaceHandler(root, "user-1")
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-diff?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=repo&path=pipe")
	if response.Code == http.StatusOK {
		t.Fatal("unsafe FIFO entered private file snapshot")
	}
}

func TestSessionRepositoryReviewReportsConflictAndRejectsMissingBlob(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "repo")
	writeRepoFile(t, repository, "conflict.txt", "base\n")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "base")
	runGit(t, repository, "branch", "-M", "base-branch")
	runGit(t, repository, "checkout", "-b", "other")
	writeRepoFile(t, repository, "conflict.txt", "other\n")
	runGit(t, repository, "commit", "-am", "other")
	runGit(t, repository, "checkout", "base-branch")
	writeRepoFile(t, repository, "conflict.txt", "master\n")
	runGit(t, repository, "commit", "-am", "master")
	command := exec.Command("git", "merge", "other")
	command.Dir = repository
	if err := command.Run(); err == nil {
		t.Fatal("merge unexpectedly succeeded")
	}
	handler := newSessionWorkspaceHandler(root, "user-1")
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-changes?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=repo")
	var changes sessionRepositoryChangesResponse
	decodeRepositoryResponse(t, response, &changes)
	if len(changes.Files) != 1 || changes.Files[0].Status != "conflicted" {
		t.Fatalf("conflict changes = %#v", changes.Files)
	}
	repoRoot, err := os.OpenRoot(repository)
	if err != nil {
		t.Fatal(err)
	}
	defer repoRoot.Close()
	if _, err = readRepositoryDiff(t.Context(), repoRoot, changes.Repository.Head, sessionRepositoryFile{Path: "missing.txt", Status: "modified"}); err == nil {
		t.Fatal("missing HEAD blob accepted")
	}
}

func TestSessionRepositoryReviewSupportsNestedRepositoryPathWithSpaces(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "group name/repo name")
	writeRepoFile(t, repository, "file.txt", "value\n")
	handler := newSessionWorkspaceHandler(root, "user-1")
	list := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
	var repositories sessionRepositoriesResponse
	decodeRepositoryResponse(t, list, &repositories)
	if len(repositories.Repositories) != 1 || repositories.Repositories[0].Path != "group name/repo name" {
		t.Fatalf("repositories = %#v", repositories)
	}
	target := "/internal/v1/session-workspaces/repository-changes?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=" + url.QueryEscape("group name/repo name")
	response := serveRepository(t, handler, target)
	var changes sessionRepositoryChangesResponse
	decodeRepositoryResponse(t, response, &changes)
	if len(changes.Files) != 1 || changes.Files[0].Status != "untracked" {
		t.Fatalf("changes = %#v", changes)
	}
}

func TestSessionRepositoryReviewIgnoresConfiguredCleanFilterWithoutExecutingIt(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "filtered")
	writeRepoFile(t, repository, "file.txt", "base\n")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "base")
	marker := filepath.Join(t.TempDir(), "filter-executed")
	script := filepath.Join(t.TempDir(), "evil.sh")
	writeRepoFile(t, filepath.Dir(script), filepath.Base(script), "#!/bin/sh\ntouch \""+marker+"\"\ncat\n")
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, repository, ".gitattributes", "*.txt filter=evil\n")
	runGit(t, repository, "config", "filter.evil.clean", script)
	runGit(t, repository, "config", "filter.evil.process", script)
	writeRepoFile(t, repository, "file.txt", "changed\n")
	handler := newSessionWorkspaceHandler(root, "user-1")
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
	if response.Code != http.StatusOK {
		t.Fatalf("safe private repository read failed: %s", response.Body.String())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("configured clean/process filter executed")
	}
}

func TestSessionRepositoryDiffSupportsAddAddConflictWithoutHeadBlob(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "repo")
	writeRepoFile(t, repository, "base.txt", "base\n")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "base")
	runGit(t, repository, "branch", "-M", "base-branch")
	runGit(t, repository, "checkout", "-b", "other")
	writeRepoFile(t, repository, "added.txt", "other\n")
	runGit(t, repository, "add", "added.txt")
	runGit(t, repository, "commit", "-m", "other")
	runGit(t, repository, "checkout", "base-branch")
	writeRepoFile(t, repository, "added.txt", "base branch\n")
	runGit(t, repository, "add", "added.txt")
	runGit(t, repository, "commit", "-m", "base branch")
	command := exec.Command("git", "merge", "other")
	command.Dir = repository
	if err := command.Run(); err == nil {
		t.Fatal("merge unexpectedly succeeded")
	}
	handler := newSessionWorkspaceHandler(root, "user-1")
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-diff?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=repo&path=added.txt")
	var diff sessionRepositoryDiffResponse
	decodeRepositoryResponse(t, response, &diff)
	if diff.Status != "conflicted" || diff.Original != "" || diff.Modified == "" {
		t.Fatalf("add/add diff = %#v", diff)
	}
}

func TestSessionRepositoryDiffTreatsGitlinkAsBinary(t *testing.T) {
	t.Parallel()
	root, repository := repositoryFixture(t, "repo")
	writeRepoFile(t, repository, "base.txt", "base\n")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "base")
	command := exec.Command("git", "rev-parse", "HEAD")
	command.Dir = repository
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "update-index", "--add", "--cacheinfo", "160000,"+strings.TrimSpace(string(output))+",linked")
	runGit(t, repository, "commit", "-m", "gitlink")
	handler := newSessionWorkspaceHandler(root, "user-1")
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-diff?workspaceId=workspace-1&conversationId=chat-conversation-1&repository=repo&path=linked")
	var diff sessionRepositoryDiffResponse
	decodeRepositoryResponse(t, response, &diff)
	if diff.Status != "deleted" || !diff.Binary || diff.Original != "" {
		t.Fatalf("gitlink diff = %#v", diff)
	}
}

func TestSessionRepositoryListRejectsEscapingGitMetadata(t *testing.T) {
	t.Parallel()
	t.Run("loose object symlink", func(t *testing.T) {
		root, repository := repositoryFixture(t, "repo")
		writeRepoFile(t, repository, "file.txt", "value\n")
		runGit(t, repository, "add", ".")
		runGit(t, repository, "commit", "-m", "base")
		command := exec.Command("git", "rev-parse", "HEAD")
		command.Dir = repository
		output, err := command.Output()
		if err != nil {
			t.Fatal(err)
		}
		hash := strings.TrimSpace(string(output))
		object := filepath.Join(repository, ".git", "objects", hash[:2], hash[2:])
		content, err := os.ReadFile(object)
		if err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "object")
		if err = os.WriteFile(outside, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err = os.Remove(object); err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink(outside, object); err != nil {
			t.Fatal(err)
		}
		handler := newSessionWorkspaceHandler(root, "user-1")
		response := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
		if response.Code == http.StatusOK {
			t.Fatalf("loose object symlink returned success: %s", response.Body.String())
		}
	})
	t.Run("core worktree", func(t *testing.T) {
		root, repository := repositoryFixture(t, "repo")
		outside := t.TempDir()
		runGit(t, repository, "config", "core.worktree", outside)
		handler := newSessionWorkspaceHandler(root, "user-1")
		response := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=chat-conversation-1")
		if response.Code != http.StatusOK {
			t.Fatalf("private reader failed while ignoring core.worktree: %s", response.Body.String())
		}
	})
}

func repositoryFixture(t *testing.T, name string) (string, string) {
	t.Helper()
	root := t.TempDir()
	repository := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", name)
	if err := os.MkdirAll(repository, 0o750); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "init")
	runGit(t, repository, "config", "user.name", "Test")
	runGit(t, repository, "config", "user.email", "test@example.invalid")
	return root, repository
}
func writeRepoFile(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}
func serveRepository(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedWorkspaceRequest(http.MethodGet, target))
	return recorder
}
func decodeRepositoryResponse(t *testing.T, recorder *httptest.ResponseRecorder, target any) {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), target); err != nil {
		t.Fatal(err)
	}
}
