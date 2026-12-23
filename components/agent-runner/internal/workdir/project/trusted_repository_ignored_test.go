package project

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadHTTPRepositoryReviewSkipsOversizedIgnoredTree(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	source := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a")
	writeRepoFile(t, source, ".gitignore", "/target/\n")
	runGit(t, source, "add", ".gitignore")
	runGit(t, source, "commit", "-m", "ignore generated target")
	thread := preparedThread(t, workspace, seed)
	repository := thread.Repositories[0].WorktreePath
	writeOversizedSparseFile(t, filepath.Join(repository, "target", "cache.bin"))
	writeRepoFile(t, repository, "hello.txt", "changed\n")
	writeRepoFile(t, repository, "note.txt", "untracked note\n")
	store := &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}
	handler := WithThreadWorkspaces(NewProjectSessionWorkspaceHandler(workspace.root, "user-1", ProjectDirectoryResolverForStore(store, workspace.root)), store, workspace)
	base := "?workspaceId=workspace-1&conversationId=thread-one"
	list := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories"+base)
	if list.Code != http.StatusOK {
		t.Fatalf("repository list status=%d body=%s", list.Code, list.Body.String())
	}
	changesResponse := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-changes"+base+"&repository=repo-a")
	var changes sessionRepositoryChangesResponse
	decodeRepositoryResponse(t, changesResponse, &changes)
	paths := map[string]bool{}
	for _, file := range changes.Files {
		paths[file.Path] = true
	}
	if !paths["hello.txt"] || !paths["note.txt"] || paths["target/cache.bin"] {
		t.Fatalf("changes include unexpected files: %+v", changes.Files)
	}
	diffResponse := serveRepository(t, handler, "/internal/v1/session-workspaces/repository-diff"+base+"&repository=repo-a&path=hello.txt")
	var diff sessionRepositoryDiffResponse
	decodeRepositoryResponse(t, diffResponse, &diff)
	if diff.Original != "original\n" || diff.Modified != "changed\n" {
		t.Fatalf("diff=%+v", diff)
	}
}

func TestTrustedRepositoryReaderSkipsOversizedIgnoredFilesAndKeepsForcedTrackedFiles(t *testing.T) {
	t.Parallel()
	directory := trustedReaderFixture(t)
	writeRepoFile(t, directory, ".gitignore", "target/\nforced.txt\n")
	writeRepoFile(t, directory, "forced.txt", "tracked despite ignore\n")
	runGit(t, directory, "add", ".gitignore")
	runGit(t, directory, "add", "-f", "forced.txt")
	runGit(t, directory, "commit", "-m", "ignore target and force tracked file")
	writeOversizedSparseFile(t, filepath.Join(directory, "target", "cache.bin"))
	reader, err := newTrustedRepositoryReader(t.Context(), directory, directory)
	if err != nil {
		t.Fatalf("reader with ignored oversized file: %v", err)
	}
	defer func() { _ = reader.Close() }()
	if _, err := os.Stat(filepath.Join(reader.Directory(), "target")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ignored target exists in private copy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "target", "cache.bin")); err != nil {
		t.Fatalf("source ignored file was changed or removed: %v", err)
	}
	if content, err := os.ReadFile(filepath.Join(reader.Directory(), "forced.txt")); err != nil || string(content) != "tracked despite ignore\n" {
		t.Fatalf("forced tracked file=%q err=%v", content, err)
	}
}

func TestTrustedRepositoryReaderStillRestrictsOversizedUnignoredFiles(t *testing.T) {
	t.Parallel()
	directory := trustedReaderFixture(t)
	writeOversizedSparseFile(t, filepath.Join(directory, "target", "cache.bin"))
	if reader, err := newTrustedRepositoryReader(t.Context(), directory, directory); err == nil {
		_ = reader.Close()
		t.Fatal("reader accepted oversized unignored file")
	} else if !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("oversized unignored file error=%v", err)
	}
}

func writeOversizedSparseFile(t *testing.T, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(trustedRepositoryMaxBytes + 1); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
}
