package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadPreparationRestartKeepsPlannedHEADAndInputs(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a", "repo-b")
	secondSource := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-b")
	runGit(t, secondSource, "branch", "skybot/"+seed.Name)
	failed, err := workspace.Prepare(t.Context(), seed)
	if err == nil || len(failed.Repositories) != 2 {
		t.Fatalf("expected partial preparation: %+v %v", failed, err)
	}
	original := failed.Repositories[0].Head
	firstSource := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a")
	writeRepoFile(t, firstSource, "hello.txt", "later source")
	runGit(t, firstSource, "add", ".")
	runGit(t, firstSource, "commit", "-m", "later")
	writeRepoFile(t, filepath.Join(seed.Context.Project.RootPath, "inputs"), "brief.md", "later brief")
	runGit(t, secondSource, "branch", "-D", "skybot/"+seed.Name)
	ready := preparedThread(t, NewThreadWorkspace(workspace.root), failed)
	if ready.Repositories[0].Head != original {
		t.Fatal("planned commit drifted")
	}
	content, err := os.ReadFile(filepath.Join(ready.Repositories[0].WorktreePath, "hello.txt"))
	if err != nil || string(content) != "original\n" {
		t.Fatalf("checkout=%s %v", content, err)
	}
	content, err = os.ReadFile(filepath.Join(ready.RootPath, "inputs", "brief.md"))
	if err != nil || string(content) != "frozen brief" {
		t.Fatalf("inputs=%s %v", content, err)
	}
}

func TestThreadCleanupRecoversRemovalBeforeManifestCommit(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a", "repo-b")
	thread := preparedThread(t, workspace, seed)
	manifest, err := workspace.readManifest(thread)
	if err != nil {
		t.Fatal(err)
	}
	if err = workspace.archive(t.Context(), manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Snapshot = true
	if err = workspace.saveManifest(manifest); err != nil {
		t.Fatal(err)
	}
	repo := thread.Repositories[0]
	if err = runThreadGit(t.Context(), workspace.sourceRepository(thread, repo), "worktree", "remove", "--", repo.WorktreePath); err != nil {
		t.Fatal(err)
	}
	cleaned, err := NewThreadWorkspace(workspace.root).Cleanup(t.Context(), thread, false)
	if err != nil {
		t.Fatal(err)
	}
	if cleaned.RootPath != workspace.archiveRoot(thread) {
		t.Fatal("archive not restored")
	}
	manifest, err = workspace.readManifest(thread)
	if err != nil || !manifest.Removed["repo-a"] || !manifest.Removed["repo-b"] {
		t.Fatalf("manifest=%+v %v", manifest, err)
	}
}

func TestThreadCleanupRecoversArchiveRenameBeforeManifestCommit(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	manifest, err := workspace.readManifest(thread)
	if err != nil {
		t.Fatal(err)
	}
	if err = workspace.archive(t.Context(), manifest); err != nil {
		t.Fatal(err)
	}
	if _, err = NewThreadWorkspace(workspace.root).Cleanup(t.Context(), thread, false); err != nil {
		t.Fatal(err)
	}
}

func TestThreadWorkspacesRejectTraversalSymlinksAndOversizedArchive(t *testing.T) {
	t.Parallel()
	for _, selected := range []string{"../outside", "/tmp/repo", "repo/../../outside"} {
		t.Run(selected, func(t *testing.T) {
			workspace, seed := threadWorkspaceFixture(t)
			seed.Repositories = []api.ThreadRepository{{Path: selected}}
			if _, err := workspace.Prepare(t.Context(), seed); err == nil {
				t.Fatal("unsafe repository accepted")
			}
		})
	}
	t.Run("symlink", func(t *testing.T) {
		workspace, seed := threadWorkspaceFixture(t, "repo-a")
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(seed.Context.Project.RootPath, "repositories", "alias")); err != nil {
			t.Fatal(err)
		}
		seed.Repositories = []api.ThreadRepository{{Path: "alias"}}
		if _, err := workspace.Prepare(t.Context(), seed); err == nil {
			t.Fatal("symlink accepted")
		}
	})
	t.Run("snapshot limit", func(t *testing.T) {
		workspace, seed := threadWorkspaceFixture(t, "repo-a")
		thread := preparedThread(t, workspace, seed)
		file, err := os.Create(filepath.Join(thread.RootPath, "artifacts", "oversized.bin"))
		if err != nil {
			t.Fatal(err)
		}
		err = file.Truncate(maxThreadFileBytes + 1)
		_ = file.Close()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = workspace.Cleanup(t.Context(), thread, false); err == nil {
			t.Fatal("oversized snapshot accepted")
		}
		if _, err = os.Stat(thread.Repositories[0].WorktreePath); err != nil {
			t.Fatal("failed snapshot removed worktree")
		}
	})
}

func TestThreadWorktreeCreationNeverExecutesCheckoutFilters(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	source := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a")
	marker := filepath.Join(workspace.root, "filter-ran")
	writeRepoFile(t, source, ".gitattributes", "hello.txt filter=unsafe\n")
	runGit(t, source, "add", ".gitattributes")
	runGit(t, source, "commit", "-m", "attributes")
	runGit(t, source, "config", "filter.unsafe.smudge", "touch "+marker)
	runGit(t, source, "config", "filter.unsafe.clean", "touch "+marker)
	thread := preparedThread(t, workspace, seed)
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("checkout filter executed")
	}
	if _, err := workspace.Cleanup(t.Context(), thread, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cleanup filter executed")
	}
}

func TestThreadQuiesceRejectionHasNoCleanupSideEffects(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	workspace.SetQuiesce(func(context.Context, string, string, bool) (func(), error) { return nil, conversations.ErrConflict })
	if _, err := workspace.Cleanup(t.Context(), thread, false); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("IDE rejection=%v", err)
	}
	if _, err := os.Stat(thread.Repositories[0].WorktreePath); err != nil {
		t.Fatal("IDE rejection removed worktree")
	}
	released := false
	workspace.SetQuiesce(func(_ context.Context, ws, root string, discard bool) (func(), error) {
		if ws != thread.WorkspaceID || root != thread.RootPath || discard {
			t.Fatal("wrong quiesce target")
		}
		return func() { released = true }, nil
	})
	if _, err := workspace.Cleanup(t.Context(), thread, false); err != nil || !released {
		t.Fatalf("cleanup=%v released=%v", err, released)
	}
}
