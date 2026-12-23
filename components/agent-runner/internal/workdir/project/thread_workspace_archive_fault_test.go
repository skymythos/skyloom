package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
)

type failedArchiveOutput struct {
	buffer         bytes.Buffer
	writes, failAt int
	failure        error
}

func (w *failedArchiveOutput) Bytes() []byte { return w.buffer.Bytes() }

func (w *failedArchiveOutput) Write(content []byte) (int, error) {
	w.writes++
	if w.writes == w.failAt {
		return 0, w.failure
	}
	return w.buffer.Write(content)
}

func archiveEncodingFixture(t *testing.T) (*trustedRepositoryReader, sessionRepositoryChangesResponse) {
	t.Helper()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	repo := thread.Repositories[0]
	writeRepoFile(t, repo.WorktreePath, "hello.txt", "changed")
	writeRepoFile(t, repo.WorktreePath, "extra.txt", "untracked")
	reader, err := workspace.registeredReader(t.Context(), thread, repo)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	files, truncated, err := readTrustedRepositoryChanges(t.Context(), reader, repo.Head)
	if err != nil || truncated || len(files) != 2 {
		t.Fatalf("archive input=%+v %v %v", files, truncated, err)
	}
	return reader, sessionRepositoryChangesResponse{Repository: sessionRepository{Path: repo.Name, Name: repo.Name, Head: repo.Head}, Files: files}
}

func TestThreadArchiveStreamingPropagatesEveryPartialWriteFailure(t *testing.T) {
	t.Parallel()
	reader, changes := archiveEncodingFixture(t)
	failure := errors.New("archive storage unavailable")
	for failAt := 1; failAt <= 11; failAt++ {
		output := &failedArchiveOutput{failAt: failAt, failure: failure}
		err := encodeThreadRepositoryArchive(t.Context(), output, reader, changes)
		if !errors.Is(err, failure) || json.Valid(output.Bytes()) {
			t.Fatalf("write=%d err=%v completeJSON=%v", failAt, err, json.Valid(output.Bytes()))
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := encodeThreadRepositoryArchive(ctx, io.Discard, reader, changes); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled encoding=%v", err)
	}
}

func TestThreadArchiveRecoveryRejectsForeignOrUnreadableCompletionMarker(t *testing.T) {
	t.Parallel()
	for _, directory := range []bool{false, true} {
		t.Run(map[bool]string{false: "foreign identity", true: "unreadable marker"}[directory], func(t *testing.T) {
			workspace, seed := threadWorkspaceFixture(t, "repo-a")
			thread := preparedThread(t, workspace, seed)
			archive := filepath.Join(workspace.stateRoot(thread), "archive")
			if err := os.MkdirAll(archive, 0o700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(archive, ".complete")
			var err error
			if directory {
				err = os.Mkdir(marker, 0o700)
			} else {
				err = os.WriteFile(marker, []byte("other-thread\nother-name"), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = workspace.Cleanup(t.Context(), thread, true); err == nil {
				t.Fatal("foreign or unreadable archive accepted")
			}
			assertRegisteredWorktreesExist(t, thread)
		})
	}
}

func TestThreadCleanupResumesAfterGitConfigurationFailureFollowingArchive(t *testing.T) {
	t.Parallel()
	for _, invalidFilter := range []bool{false, true} {
		t.Run(map[bool]string{false: "malformed config", true: "unsafe filter key"}[invalidFilter], func(t *testing.T) {
			workspace, seed := threadWorkspaceFixture(t, "repo-a")
			thread := preparedThread(t, workspace, seed)
			source := workspace.sourceRepository(thread, thread.Repositories[0])
			name := filepath.Join(source, ".git", "config")
			original, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if invalidFilter {
				runGit(t, source, "config", "filter.bad name.clean", "must-not-execute")
			} else if err = os.WriteFile(name, append(original, []byte("\n[broken\n")...), 0o600); err != nil {
				t.Fatal(err)
			}
			cleaning, err := workspace.Cleanup(t.Context(), thread, false)
			if err == nil || errors.Is(err, conversations.ErrConflict) {
				t.Fatalf("post-archive failure misclassified: %v", err)
			}
			if cleaning.RootPath != workspace.archiveRoot(thread) {
				t.Fatal("completed archive not retained for reading")
			}
			assertRegisteredWorktreesExist(t, thread)
			manifest, err := workspace.readManifest(thread)
			if err != nil || !manifest.Snapshot || manifest.Removed["repo-a"] {
				t.Fatalf("failed removal journal=%+v %v", manifest, err)
			}
			if err = os.WriteFile(name, original, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err = workspace.Cleanup(t.Context(), cleaning, false); err != nil {
				t.Fatalf("configuration recovery=%v", err)
			}
		})
	}
}

func TestThreadArchiveDoesNotReturnEmptyDiffWhenSnapshotIsMissingOrCorrupt(t *testing.T) {
	t.Parallel()
	for _, content := range []string{"missing", "{broken", `{"changes":{"repository":{"path":"other"}},"diffs":{}}`} {
		t.Run(content, func(t *testing.T) {
			workspace, seed := threadWorkspaceFixture(t, "repo-a")
			thread := preparedThread(t, workspace, seed)
			cleaned, err := workspace.Cleanup(t.Context(), thread, false)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(workspace.stateRoot(thread), "archive", "repositories", "repo-a.json")
			if content == "missing" {
				err = os.Remove(name)
			} else {
				err = os.WriteFile(name, []byte(content), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = workspace.readRepositoryArchive(cleaned, "repo-a"); err == nil {
				t.Fatal("missing or corrupt history returned a successful empty diff")
			}
			if _, err = workspace.readRepositoryArchive(cleaned, "../outside"); !errors.Is(err, conversations.ErrInvalid) {
				t.Fatalf("invalid repository=%v", err)
			}
		})
	}
}

func TestThreadArchiveExcludesNestedGitMetadataButKeepsUserFiles(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	thread := preparedThread(t, workspace, seed)
	nested := filepath.Join(thread.RootPath, "inputs", "nested")
	if err := os.MkdirAll(filepath.Join(nested, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, filepath.Join(nested, ".git"), "config", "private metadata")
	writeRepoFile(t, nested, "source.txt", "user source")
	cleaned, err := workspace.Cleanup(t.Context(), thread, false)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(cleaned.RootPath, "inputs", "nested", "source.txt"))
	if err != nil || string(content) != "user source" {
		t.Fatalf("nested source=%s %v", content, err)
	}
	if _, err = os.Stat(filepath.Join(cleaned.RootPath, "inputs", "nested", ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Git metadata copied into archive")
	}
}

func TestThreadCopyRejectsMissingSourceTargetAndDirectoryAsFile(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if _, _, err = openThreadCopySource(root, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err = root.Mkdir("directory", 0o750); err != nil {
		t.Fatal(err)
	}
	if _, _, err = openThreadCopySource(root, "directory"); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("directory copied as a file: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err = copyThreadTree(t.Context(), missing, root.Name(), true); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err = copyThreadTree(t.Context(), root.Name(), missing, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
