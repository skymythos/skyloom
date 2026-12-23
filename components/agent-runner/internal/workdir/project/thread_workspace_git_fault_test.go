package project

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadPreparationRejectsUnbornRepositoryAndKeepsSameNamesIsolated(t *testing.T) {
	t.Parallel()
	t.Run("unborn repository", func(t *testing.T) {
		workspace, seed := threadWorkspaceFixture(t)
		source := filepath.Join(seed.Context.Project.RootPath, "repositories", "unborn")
		if err := os.Mkdir(source, 0o750); err != nil {
			t.Fatal(err)
		}
		runGit(t, source, "init")
		seed.Repositories = []api.ThreadRepository{{Path: "unborn"}}
		if _, err := workspace.Prepare(t.Context(), seed); err == nil {
			t.Fatal("unborn repository accepted as a frozen commit")
		}
		if _, err := os.Stat(workspace.threadRoot(seed)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unborn preparation created a worktree")
		}
	})
	t.Run("same repository names", func(t *testing.T) {
		workspace, seed := threadWorkspaceFixture(t, "owner-a/MyRepo", "owner-b/MyRepo")
		thread := preparedThread(t, workspace, seed)
		for i, repo := range thread.Repositories {
			want := filepath.Join(thread.RootPath, "repositories", filepath.FromSlash(seed.Repositories[i].Path))
			if repo.WorktreePath != want {
				t.Fatalf("worktree=%q want %q", repo.WorktreePath, want)
			}
			if _, err := os.Stat(filepath.Join(want, "hello.txt")); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := NewThreadWorkspace(workspace.root).Prepare(t.Context(), thread); err != nil {
			t.Fatalf("restore: %v", err)
		}
		cleaned, err := workspace.Cleanup(t.Context(), thread, false)
		if err != nil {
			t.Fatalf("cleanup: %v", err)
		}
		for _, repo := range thread.Repositories {
			archive, err := workspace.readRepositoryArchive(cleaned, repo.Path)
			if err != nil || archive.Changes.Repository.Path != repo.Path {
				t.Fatalf("archive %s: %+v %v", repo.Path, archive, err)
			}
		}
	})
}

func TestThreadPreparationRestoresLegacyNestedWorktree(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "owner/MyRepo")
	thread := preparedThread(t, workspace, seed)
	manifest, err := workspace.readManifest(thread)
	if err != nil {
		t.Fatal(err)
	}
	repo := &manifest.Thread.Repositories[0]
	legacy := filepath.Join(thread.RootPath, "repositories", "MyRepo")
	runGit(t, workspace.sourceRepository(thread, *repo), "worktree", "move", repo.WorktreePath, legacy)
	repo.WorktreePath = legacy
	if err = workspace.saveManifest(manifest); err != nil {
		t.Fatal(err)
	}
	restored, err := NewThreadWorkspace(workspace.root).Prepare(t.Context(), manifest.Thread)
	if err != nil || restored.Repositories[0].WorktreePath != legacy {
		t.Fatalf("legacy restore: %+v %v", restored.Repositories, err)
	}
	if _, err = os.Stat(filepath.Join(legacy, "hello.txt")); err != nil {
		t.Fatal(err)
	}
	cleaned, err := workspace.Cleanup(t.Context(), restored, false)
	if err != nil {
		t.Fatalf("legacy cleanup: %v", err)
	}
	archive, err := workspace.readRepositoryArchive(cleaned, "MyRepo")
	if err != nil || archive.Changes.Repository.Path != "MyRepo" {
		t.Fatalf("legacy archive: %+v %v", archive, err)
	}
}

func TestThreadCleanupRejectsChangedRegisteredBranchWithoutRemovingCode(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	repo := thread.Repositories[0]
	runGit(t, repo.WorktreePath, "branch", "-m", "foreign-branch")
	if _, err := workspace.Cleanup(t.Context(), thread, true); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("changed branch accepted: %v", err)
	}
	assertRegisteredWorktreesExist(t, thread)
	runGit(t, repo.WorktreePath, "branch", "-m", "skybot/"+thread.Name)
	if _, err := workspace.Cleanup(t.Context(), thread, false); err != nil {
		t.Fatalf("branch restoration=%v", err)
	}
}

func TestThreadCleanupNeverAdoptsForeignCheckoutAtRegisteredPath(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	repo := thread.Repositories[0]
	moved := filepath.Join(workspace.root, "moved-worktree")
	runGit(t, workspace.sourceRepository(thread, repo), "worktree", "move", repo.WorktreePath, moved)
	runGit(t, workspace.root, "clone", "--no-hardlinks", workspace.sourceRepository(thread, repo), repo.WorktreePath)
	writeRepoFile(t, repo.WorktreePath, "personal.txt", "foreign checkout")
	if _, err := workspace.Cleanup(t.Context(), thread, true); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("foreign common Git directory accepted: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(repo.WorktreePath, "personal.txt"))
	if err != nil || string(content) != "foreign checkout" {
		t.Fatalf("foreign checkout changed: %s %v", content, err)
	}
	if _, err = os.Stat(filepath.Join(moved, ".git")); err != nil {
		t.Fatal("actual registered worktree was removed")
	}
}

func TestThreadCleanupRecoveryRejectsMovedWorktreeInsteadOfDeletingByName(t *testing.T) {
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
	manifest.Snapshot = true
	if err = workspace.saveManifest(manifest); err != nil {
		t.Fatal(err)
	}
	repo := thread.Repositories[0]
	moved := filepath.Join(workspace.root, "moved-worktree")
	source := workspace.sourceRepository(thread, repo)
	runGit(t, source, "worktree", "move", repo.WorktreePath, moved)
	if _, err = workspace.Cleanup(t.Context(), thread, true); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("moved worktree treated as removed: %v", err)
	}
	if _, err = os.Stat(filepath.Join(moved, "hello.txt")); err != nil {
		t.Fatal("moved worktree was deleted")
	}
	runGit(t, source, "worktree", "move", moved, repo.WorktreePath)
	if _, err = workspace.Cleanup(t.Context(), thread, false); err != nil {
		t.Fatalf("exact registration restored=%v", err)
	}
}

func TestThreadCleanupRequiresArchiveBeforeRecoveringMissingWorktree(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	repo := thread.Repositories[0]
	source := workspace.sourceRepository(thread, repo)
	runGit(t, source, "worktree", "remove", repo.WorktreePath)
	if _, err := workspace.Cleanup(t.Context(), thread, false); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("missing unsnapshotted worktree=%v", err)
	}
	if _, err := os.Stat(workspace.archiveRoot(thread)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing code was archived as an empty successful snapshot")
	}
}

func TestThreadCleanupRejectsTruncatedChangeEnumerationBeforeRemoval(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	directory := thread.Repositories[0].WorktreePath
	for index := range maxRepositoryChanges {
		name := filepath.Join(directory, strings.Repeat("x", index/1000+1)+"-"+string(rune(0x4e00+index)))
		if err := os.WriteFile(name, []byte("new"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := workspace.Cleanup(t.Context(), thread, true); !errors.Is(err, conversations.ErrConflict) || !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("truncated changes accepted: %v", err)
	}
	assertRegisteredWorktreesExist(t, thread)
}

func TestThreadMissingGitObjectCannotBecomeEmptySuccessfulArchive(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	manifest, err := workspace.readManifest(thread)
	if err != nil {
		t.Fatal(err)
	}
	repo := thread.Repositories[0]
	object := filepath.Join(workspace.sourceRepository(thread, repo), ".git", "objects", repo.Head[:2], repo.Head[2:])
	if err = os.Remove(object); err != nil {
		t.Fatal(err)
	}
	if _, err = workspace.Cleanup(t.Context(), thread, true); err == nil {
		t.Fatal("missing Git object passed preflight")
	}
	if err = workspace.archive(t.Context(), manifest); err == nil {
		t.Fatal("missing Git object became an empty successful archive")
	}
	assertRegisteredWorktreesExist(t, thread)
	if _, err = os.Stat(filepath.Join(workspace.stateRoot(thread), "archive", ".complete")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed archive was committed")
	}
}

func TestThreadMaterializationRejectsGitlinkWithoutExecutingSubmodule(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	source := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a")
	reader, err := newTrustedRepositoryReader(t.Context(), source, workspace.root)
	if err != nil {
		t.Fatal(err)
	}
	head, err := reader.Run(t.Context(), "rev-parse", "--verify", "HEAD")
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, source, "update-index", "--add", "--cacheinfo", "160000,"+strings.TrimSpace(string(head))+",submodule")
	runGit(t, source, "commit", "-m", "gitlink")
	failed, err := workspace.Prepare(t.Context(), seed)
	if !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("gitlink was materialized: %v", err)
	}
	if _, err = os.Stat(filepath.Join(failed.RootPath, "repositories", "repo-a", "submodule")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("submodule checkout was executed")
	}
}

func TestThreadMaterializationEnforcesBlobAndAggregateLimits(t *testing.T) {
	t.Parallel()
	t.Run("oversized blob", func(t *testing.T) {
		workspace, seed := threadWorkspaceFixture(t, "repo-a")
		source := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a")
		file, err := os.Create(filepath.Join(source, "large.bin"))
		if err != nil {
			t.Fatal(err)
		}
		err = file.Truncate(maxThreadFileBytes + 1)
		_ = file.Close()
		if err != nil {
			t.Fatal(err)
		}
		runGit(t, source, "add", "large.bin")
		runGit(t, source, "commit", "-m", "large blob")
		if _, err = workspace.Prepare(t.Context(), seed); !errors.Is(err, errRepositoryReadRestricted) {
			t.Fatalf("oversized checkout=%v", err)
		}
	})
	t.Run("aggregate budget", func(t *testing.T) {
		workspace, seed := threadWorkspaceFixture(t, "repo-a")
		thread := preparedThread(t, workspace, seed)
		repo := thread.Repositories[0]
		reader, err := workspace.registeredReader(t.Context(), thread, repo)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = reader.Close() }()
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = root.Close() }()
		total := maxThreadSnapshotBytes
		err = materializeThreadFile(t.Context(), reader, root, repo.Head, "100644 blob "+repo.Head+"\thello.txt", &total)
		if !errors.Is(err, errRepositoryReadRestricted) {
			t.Fatalf("aggregate checkout budget=%v", err)
		}
		if _, err = root.Stat("hello.txt"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("over-budget blob was written")
		}
	})
}
