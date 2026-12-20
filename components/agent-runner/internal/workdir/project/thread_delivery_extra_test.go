package project

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	"golang.org/x/sys/unix"
)

// 已跟踪文件被删除仍是合法 Git diff；其余未忽略的特殊文件不能进入证据快照。
func TestDeliveryTrackedDeletionAndUnsafeEntries(t *testing.T) {
	t.Parallel()
	t.Run("tracked deletion", func(t *testing.T) {
		w, seed := threadWorkspaceFixture(t, "repo")
		thread := preparedThread(t, w, seed)
		before, err := w.CaptureDelivery(t.Context(), thread)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(thread.Repositories[0].WorktreePath, "hello.txt")); err != nil {
			t.Fatal(err)
		}
		after, err := w.CaptureDelivery(t.Context(), thread)
		if err != nil || after[0].ContentDigest == before[0].ContentDigest {
			t.Fatalf("tracked deletion: %v, %+v", err, after)
		}
	})
	t.Run("symlink parent", func(t *testing.T) {
		w, seed := threadWorkspaceFixture(t, "repo")
		thread := preparedThread(t, w, seed)
		directory := thread.Repositories[0].WorktreePath
		if err := os.Mkdir(filepath.Join(directory, "nested"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeRepoFile(t, directory, "nested/visible.txt", "in worktree")
		runGit(t, directory, "add", "nested/visible.txt")
		if err := os.RemoveAll(filepath.Join(directory, "nested")); err != nil {
			t.Fatal(err)
		}
		outside := t.TempDir()
		writeRepoFile(t, outside, "visible.txt", "outside")
		if err := os.Symlink(outside, filepath.Join(directory, "nested")); err != nil {
			t.Fatal(err)
		}
		if _, err := w.CaptureDelivery(t.Context(), thread); !errors.Is(err, errRepositoryReadConflict) || !errors.Is(err, conversations.ErrConflict) {
			t.Fatalf("followed external directory: %v", err)
		}
	})
	t.Run("fifo", func(t *testing.T) {
		w, seed := threadWorkspaceFixture(t, "repo")
		thread := preparedThread(t, w, seed)
		if err := unix.Mkfifo(filepath.Join(thread.Repositories[0].WorktreePath, "pipe"), 0o600); err != nil {
			t.Fatal(err)
		}
		reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = reader.Close() }()
		source, err := safefs.OpenReadOnlyMetadata(reader.original)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = source.Close() }()
		original, err := os.OpenRoot(reader.original)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = original.Close() }()
		private, err := os.OpenRoot(reader.directory)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = private.Close() }()
		err = reader.copyDeliveryEntry(source, original, private, &trustedRepositoryCopy{ctx: t.Context()}, "pipe", false)
		if !errors.Is(err, errRepositoryReadRestricted) {
			t.Fatalf("special file accepted: %v", err)
		}
	})
}

func TestDeliveryRejectsUntrackedByteBudget(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	thread := preparedThread(t, w, seed)
	file, err := os.Create(filepath.Join(thread.Repositories[0].WorktreePath, "huge.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(trustedRepositoryMaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.CaptureDelivery(t.Context(), thread); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("over-budget evidence accepted: %v", err)
	}
}

func TestDeliveryRejectsChangedPathSetAndPrivateContent(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"new source path", "private content"} {
		t.Run(change, func(t *testing.T) {
			w, seed := threadWorkspaceFixture(t, "repo")
			thread := preparedThread(t, w, seed)
			reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reader.Close() }()
			paths, _, err := reader.deliveryPaths(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if change == "new source path" {
				writeRepoFile(t, reader.original, "late.txt", "late")
			} else {
				writeRepoFile(t, reader.directory, "hello.txt", "tampered private copy")
			}
			if err := reader.deliverySourceUnchanged(t.Context(), paths); !errors.Is(err, errRepositoryReadConflict) {
				t.Fatalf("%s accepted: %v", change, err)
			}
		})
	}
}

func TestDeliveryRejectsGitInspectionFailure(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	thread := preparedThread(t, w, seed)
	reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reader.deliveryGitPaths(ctx, "--cached"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Git inspection: %v", err)
	}
	if err := os.WriteFile(filepath.Join(reader.gitDirectory, "index"), []byte("invalid index"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reader.deliveryPaths(t.Context()); !errors.Is(err, errRepositoryReadConflict) {
		t.Fatalf("invalid index accepted: %v", err)
	}
	if _, err := parseDeliveryPaths([]byte("../escape\x00")); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("unsafe Git path accepted: %v", err)
	}
}

func TestDeliveryMetadataMissingChangedAndUnsafe(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	thread := preparedThread(t, w, seed)
	git := filepath.Join(w.sourceRepository(thread, thread.Repositories[0]), ".git")
	writeRepoFile(t, git, "info/exclude", "private-cache/\n")
	reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	if err := os.Remove(filepath.Join(git, "info/exclude")); err != nil {
		t.Fatal(err)
	}
	if err := reader.deliveryMetadataUnchanged(t.Context()); !errors.Is(err, errRepositoryReadConflict) {
		t.Fatalf("removed ignore rules accepted: %v", err)
	}
	if err := os.WriteFile(filepath.Join(reader.gitDirectory, "HEAD"), []byte("ref: ../escape\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.deliveryMetadataChecks(); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("unsafe private ref accepted: %v", err)
	}
}

func TestDeliveryHashRejectsUnsafePathAndChangedLink(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	readRoot, err := safefs.OpenReadOnlyMetadata(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = readRoot.Close() }()
	if _, err := hashDeliveryEntry(t.Context(), readRoot, root, sha256.New(), "../escape"); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("unsafe path accepted: %v", err)
	}
	if err := os.Symlink("first", filepath.Join(directory, "link")); err != nil {
		t.Fatal(err)
	}
	info, err := root.Lstat("link")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hashDeliveryLink(root, rejectDeliveryOutput{}, "link", info); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("failed hash sink: %v", err)
	}
	if err := os.Remove(filepath.Join(directory, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := hashDeliveryLink(root, sha256.New(), "link", info); err == nil {
		t.Fatal("removed link was hashed")
	}
	if err := os.Symlink("second", filepath.Join(directory, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := hashDeliveryLink(root, sha256.New(), "link", info); !errors.Is(err, errRepositoryReadConflict) {
		t.Fatalf("replaced link accepted: %v", err)
	}
}

func TestDeliveryRegistrationRejectsWrongBranchWithoutPartialResult(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo-a", "repo-b")
	thread := preparedThread(t, w, seed)
	reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	wrong := thread.Repositories[0]
	wrong.Path = "foreign"
	if err := w.verifyDeliveryReader(t.Context(), reader, thread, wrong); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("foreign source association accepted: %v", err)
	}
	runGit(t, thread.Repositories[1].WorktreePath, "checkout", "-b", "wrong-branch")
	if result, err := w.CaptureDelivery(t.Context(), thread); !errors.Is(err, conversations.ErrConflict) || len(result) != 0 {
		t.Fatalf("partially captured foreign branch: result=%+v err=%v", result, err)
	}
}

// 复制结束后源文件或私有副本变为特殊文件时，拒绝给出看似完整的摘要。
func TestDeliveryRejectsDigestSourceAndPrivateFailures(t *testing.T) {
	t.Parallel()
	for _, side := range []string{"source", "private"} {
		t.Run(side, func(t *testing.T) {
			w, seed := threadWorkspaceFixture(t, "repo")
			thread := preparedThread(t, w, seed)
			reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reader.Close() }()
			paths, _, err := reader.deliveryPaths(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			directory := reader.original
			if side == "private" {
				directory = reader.directory
			}
			name := filepath.Join(directory, "hello.txt")
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
			if err := unix.Mkfifo(name, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := reader.deliverySourceUnchanged(t.Context(), paths); !errors.Is(err, errRepositoryReadRestricted) {
				t.Fatalf("%s special file accepted: %v", side, err)
			}
		})
	}
}

func TestDeliveryCopyRejectsBudgetAndPrivateParentConflict(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	thread := preparedThread(t, w, seed)
	reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	source, original, private := deliveryTestRoots(t, reader)
	if err := reader.copyDeliveryEntry(source, original, private, &trustedRepositoryCopy{ctx: t.Context(), bytes: trustedRepositoryMaxBytes}, "hello.txt", true); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("copy beyond budget: %v", err)
	}
	if err := os.Mkdir(filepath.Join(reader.original, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, reader.original, "nested/new.txt", "evidence")
	writeRepoFile(t, reader.directory, "nested", "blocks directory")
	if err := reader.copyDeliveryEntry(source, original, private, &trustedRepositoryCopy{ctx: t.Context()}, "nested/new.txt", false); err == nil {
		t.Fatal("private path collision accepted")
	}
	if err := os.RemoveAll(filepath.Join(reader.original, "nested")); err != nil {
		t.Fatal(err)
	}
	if _, skip, err := deliveryFileInfo(source, original, "nested/new.txt", true); err != nil || !skip {
		t.Fatalf("tracked parent deletion: skip=%v err=%v", skip, err)
	}
}

func deliveryTestRoots(t *testing.T, reader *trustedRepositoryReader) (*safefs.Root, *os.Root, *os.Root) {
	t.Helper()
	source, err := safefs.OpenReadOnlyMetadata(reader.original)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	original, err := os.OpenRoot(reader.original)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = original.Close() })
	private, err := os.OpenRoot(reader.directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = private.Close() })
	return source, original, private
}

func TestDeliveryFingerprintRejectsMissingAndUnsafeMetadata(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	thread := preparedThread(t, w, seed)
	reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	missing, err := metadataFileFingerprint(t.Context(), reader.gitDirectory, "no-such-ref")
	if err != nil || missing.present {
		t.Fatalf("missing metadata: %+v %v", missing, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := metadataFileFingerprint(ctx, reader.gitDirectory, "HEAD"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled metadata read: %v", err)
	}
	if _, err := metadataFileFingerprint(t.Context(), reader.gitDirectory, "refs"); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("directory metadata accepted: %v", err)
	}
	if _, err := metadataFileFingerprint(t.Context(), filepath.Join(reader.gitDirectory, "absent"), "HEAD"); err == nil {
		t.Fatal("missing metadata root accepted")
	}
}

func TestDeliveryDigestRejectsTotalBudgetAndExternalParent(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	paths := make([]string, 9)
	for i := range paths {
		paths[i] = "part-" + string(rune('a'+i))
		file, err := os.Create(filepath.Join(directory, paths[i]))
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(maxThreadFileBytes); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := deliveryTreeDigest(t.Context(), directory, paths); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("oversized tree accepted: %v", err)
	}
	outside := t.TempDir()
	writeRepoFile(t, outside, "visible.txt", "outside")
	if err := os.Symlink(outside, filepath.Join(directory, "external")); err != nil {
		t.Fatal(err)
	}
	if _, err := deliveryTreeDigest(t.Context(), directory, []string{"external/visible.txt"}); !errors.Is(err, errRepositoryReadConflict) {
		t.Fatalf("followed external parent: %v", err)
	}
}

func TestDeliveryCopyRejectsChangedGitIndexAndMissingPrivateTree(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"index", "private tree"} {
		t.Run(change, func(t *testing.T) {
			w, seed := threadWorkspaceFixture(t, "repo")
			thread := preparedThread(t, w, seed)
			reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reader.Close() }()
			if change == "index" {
				err = os.WriteFile(filepath.Join(reader.gitDirectory, "index"), []byte("invalid index"), 0o600)
			} else {
				err = os.RemoveAll(reader.directory)
			}
			if err != nil {
				t.Fatal(err)
			}
			source, err := safefs.OpenReadOnlyMetadata(reader.original)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = source.Close() }()
			if err := reader.copyDeliveryFiles(t.Context(), source, &trustedRepositoryCopy{ctx: t.Context()}); err == nil {
				t.Fatalf("%s accepted", change)
			}
		})
	}
}

func TestDeliveryRejectsReplacedLinkAndMetadata(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	thread := preparedThread(t, w, seed)
	reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	source, original, private := deliveryTestRoots(t, reader)
	linkPath := filepath.Join(reader.original, "link")
	if err := os.Symlink("first", linkPath); err != nil {
		t.Fatal(err)
	}
	info, err := original.Lstat("link")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(linkPath); err != nil {
		t.Fatal(err)
	}
	if err := reader.copyDeliveryLink(original, &trustedRepositoryCopy{ctx: t.Context()}, "link", info); err == nil {
		t.Fatal("removed link accepted")
	}
	if err := os.Symlink("second", linkPath); err != nil {
		t.Fatal(err)
	}
	if err := reader.copyDeliveryLink(original, &trustedRepositoryCopy{ctx: t.Context()}, "link", info); !errors.Is(err, errRepositoryReadConflict) {
		t.Fatalf("replaced link accepted: %v", err)
	}
	current, err := original.Lstat("link")
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.copyDeliveryLink(original, &trustedRepositoryCopy{ctx: t.Context(), bytes: trustedRepositoryMaxBytes}, "link", current); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("over-budget link accepted: %v", err)
	}
	if err := reader.copyDeliveryEntry(source, original, private, &trustedRepositoryCopy{ctx: t.Context(), bytes: trustedRepositoryMaxBytes + 1}, "hello.txt", true); !errors.Is(err, errRepositoryReadRestricted) {
		t.Fatalf("exhausted copy budget accepted: %v", err)
	}
}

func TestDeliveryRejectsLinkedGitMetadataSubstitution(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	thread := preparedThread(t, w, seed)
	reader, err := newTrustedRepositoryDeliveryReader(t.Context(), thread.Repositories[0].WorktreePath, w.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	outside := filepath.Join(t.TempDir(), "HEAD")
	writeRepoFile(t, filepath.Dir(outside), "HEAD", "ref: refs/heads/foreign\n")
	head := filepath.Join(reader.sourceGit, "HEAD")
	if err := os.Remove(head); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, head); err != nil {
		t.Fatal(err)
	}
	if err := reader.deliveryMetadataUnchanged(t.Context()); err == nil {
		t.Fatal("linked Git metadata symlink accepted")
	}
	if err := os.Remove(filepath.Join(reader.gitDirectory, "HEAD")); err != nil {
		t.Fatal(err)
	}
	if err := reader.deliveryMetadataUnchanged(t.Context()); err == nil {
		t.Fatal("missing private HEAD accepted")
	}
	if err := reader.captureDeliveryMetadata(t.Context()); err == nil {
		t.Fatal("missing private HEAD accepted")
	}
}
