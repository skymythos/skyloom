package project

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
)

func TestThreadArchiveBudgetRejectsDiffExpansionBeforeAnyWorktreeRemoval(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a", "repo-b")
	thread := preparedThread(t, workspace, seed)
	for _, repo := range thread.Repositories {
		writeRepoFile(t, repo.WorktreePath, "large.txt", strings.Repeat("n", 8192))
	}
	workspace.archiveLimit = 24 << 10
	if _, err := workspace.Cleanup(t.Context(), thread, true); !errors.Is(err, errThreadArchiveBudget) || !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("budget rejection=%v", err)
	}
	for _, repo := range thread.Repositories {
		if _, err := os.Stat(repo.WorktreePath); err != nil {
			t.Fatal("budget rejection removed a worktree")
		}
	}
	if _, err := os.Stat(filepath.Join(workspace.archiveRoot(thread), ".complete")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("incomplete archive was committed")
	}
	writeRepoFile(t, thread.Repositories[0].WorktreePath, "large.txt", "updated after rejected cleanup")
	workspace.archiveLimit = maxThreadSnapshotBytes
	cleaned, err := workspace.Cleanup(t.Context(), thread, true)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := workspace.readRepositoryArchive(cleaned, "repo-a")
	if err != nil || archive.Diffs["large.txt"].Modified != "updated after rejected cleanup" {
		t.Fatalf("stale archive reused: %+v %v", archive, err)
	}
}

func TestThreadArchiveMetadataCannotCollideWithUserRootFiles(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	writeRepoFile(t, thread.RootPath, ".complete", "user marker")
	writeRepoFile(t, thread.RootPath, ".thread-repo-a.json", "user data")
	cleaned, err := workspace.Cleanup(t.Context(), thread, false)
	if err != nil {
		t.Fatal(err)
	}
	marker, err := os.ReadFile(filepath.Join(cleaned.RootPath, ".complete"))
	if err != nil || string(marker) != "user marker" {
		t.Fatalf("user marker=%s %v", marker, err)
	}
	if _, err = workspace.readRepositoryArchive(cleaned, "repo-a"); err != nil {
		t.Fatal(err)
	}
}

func TestThreadArchiveWriterSharesOneBudgetAndNeverWritesPastIt(t *testing.T) {
	t.Parallel()
	budget := &threadArchiveBudget{remaining: 6}
	var one, two bytes.Buffer
	first, second := threadArchiveWriter{output: &one, budget: budget}, threadArchiveWriter{output: &two, budget: budget}
	if _, err := first.Write([]byte("1234")); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Write([]byte("567")); !errors.Is(err, errThreadArchiveBudget) {
		t.Fatal(err)
	}
	if one.String() != "1234" || two.Len() != 0 || budget.remaining != 2 {
		t.Fatal("budget is per-file or overran")
	}
}

func TestThreadArchiveDecodeEnforcesCompleteSingleBoundedJSON(t *testing.T) {
	t.Parallel()
	valid := `{"changes":{"repository":{"path":"repo"},"files":[]},"diffs":{}}`
	if _, err := decodeThreadRepositoryArchive(strings.NewReader(valid), int64(len(valid))); err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{valid + "{}", valid + strings.Repeat(" ", 32), valid[:len(valid)-1]} {
		if _, err := decodeThreadRepositoryArchive(strings.NewReader(content), int64(len(valid))); err == nil {
			t.Fatalf("invalid archive accepted: %q", content)
		}
	}
}
