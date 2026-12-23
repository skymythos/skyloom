package project

import (
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"os"
	"path/filepath"
	"testing"
)

// 真实Git worktree：未提交文件内容变化必须改变内容摘要，base保持创建版本。
func TestThreadDeliveryCapturesWorkingContent(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	th := preparedThread(t, w, seed)
	first, err := w.CaptureDelivery(t.Context(), th)
	if err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, th.Repositories[0].WorktreePath, "hello.txt", "changed\n")
	writeRepoFile(t, th.Repositories[0].WorktreePath, "new.txt", "untracked\n")
	second, err := w.CaptureDelivery(t.Context(), th)
	if err != nil {
		t.Fatal(err)
	}
	if first[0].ContentDigest == second[0].ContentDigest || second[0].DiffDigest == "" || second[0].BaseHead != th.Repositories[0].Head {
		t.Fatalf("capture=%+v", second)
	}
}

func TestThreadDeliveryIgnoresDependenciesButIncludesUntrackedFiles(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	th := preparedThread(t, w, seed)
	directory := th.Repositories[0].WorktreePath
	writeRepoFile(t, directory, ".gitignore", "node_modules\ndist/\n")
	first, err := w.CaptureDelivery(t.Context(), th)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(directory, "node_modules")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(directory, "dist"), 0o700); err != nil {
		t.Fatal(err)
	}
	large, err := os.Create(filepath.Join(directory, "dist", "bundle"))
	if err != nil {
		t.Fatal(err)
	}
	if err := large.Truncate(trustedRepositoryMaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = large.Close()
	ignored, err := w.CaptureDelivery(t.Context(), th)
	if err != nil || ignored[0].ContentDigest != first[0].ContentDigest {
		t.Fatalf("ignored dependency changed capture: %v, %+v", err, ignored)
	}
	writeRepoFile(t, directory, "new.txt", "untracked evidence\n")
	withFile, err := w.CaptureDelivery(t.Context(), th)
	if err != nil || withFile[0].ContentDigest == ignored[0].ContentDigest {
		t.Fatalf("untracked file absent: %v, %+v", err, withFile)
	}
}

func TestThreadDeliveryHashesTrackedSymlinkWithoutFollowing(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	th := preparedThread(t, w, seed)
	directory := th.Repositories[0].WorktreePath
	if err := os.Symlink("hello.txt", filepath.Join(directory, "link.txt")); err != nil {
		t.Fatal(err)
	}
	runGit(t, directory, "add", "link.txt")
	first, err := w.CaptureDelivery(t.Context(), th)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(directory, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-target.txt", filepath.Join(directory, "link.txt")); err != nil {
		t.Fatal(err)
	}
	second, err := w.CaptureDelivery(t.Context(), th)
	if err != nil || first[0].ContentDigest == second[0].ContentDigest {
		t.Fatalf("symlink target metadata not captured: %v, %+v", err, second)
	}
}

func TestThreadDeliveryRejectsChangeAfterPrivateCopy(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	th := preparedThread(t, w, seed)
	directory := th.Repositories[0].WorktreePath
	reader, err := newTrustedRepositoryDeliveryReader(t.Context(), directory, w.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	paths, _, err := reader.deliveryPaths(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, directory, "hello.txt", "changed while capturing\n")
	if err := reader.deliverySourceUnchanged(t.Context(), paths); !errors.Is(err, errRepositoryReadConflict) {
		t.Fatalf("changed source accepted: %v", err)
	}
}

func TestThreadDeliveryRejectsMetadataChangeAfterPrivateCopy(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"HEAD", "index"} {
		t.Run(name, func(t *testing.T) {
			w, seed := threadWorkspaceFixture(t, "repo")
			th := preparedThread(t, w, seed)
			reader, err := newTrustedRepositoryDeliveryReader(t.Context(), th.Repositories[0].WorktreePath, w.root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reader.Close() }()
			paths, _, err := reader.deliveryPaths(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.OpenFile(filepath.Join(reader.sourceGit, name), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.Write([]byte("changed")); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			if err := reader.deliverySourceUnchanged(t.Context(), paths); !errors.Is(err, errRepositoryReadConflict) {
				t.Fatalf("changed %s accepted: %v", name, err)
			}
		})
	}
}

// 清理后的目录和伪造路径必须拒绝；未跟踪链接只记录目标字符串，不读取目标内容。
func TestThreadDeliveryRejectsInactiveAndForeignWorkspace(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	th := preparedThread(t, w, seed)
	inactive := th
	inactive.State = "cleaned"
	if _, err := w.CaptureDelivery(t.Context(), inactive); err == nil {
		t.Fatal("inactive workspace captured")
	}
	forged := th
	forged.Repositories = append([]api.ThreadRepository{}, th.Repositories...)
	forged.Repositories[0].WorktreePath = t.TempDir()
	if _, err := w.CaptureDelivery(t.Context(), forged); err == nil {
		t.Fatal("foreign path captured")
	}
	before, err := w.CaptureDelivery(t.Context(), th)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeRepoFile(t, outside, "secret.txt", "outside scope")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(th.Repositories[0].WorktreePath, "escape")); err != nil {
		t.Fatal(err)
	}
	after, err := w.CaptureDelivery(t.Context(), th)
	if err != nil || after[0].ContentDigest == before[0].ContentDigest {
		t.Fatalf("link itself not captured: %v", err)
	}
}

func TestThreadDeliveryTracksRepositoryChangedFlag(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	th := preparedThread(t, w, seed)
	clean, err := w.CaptureDelivery(t.Context(), th)
	if err != nil || clean[0].Changed {
		t.Fatalf("clean repo reported changed: %+v err=%v", clean, err)
	}
	writeRepoFile(t, th.Repositories[0].WorktreePath, "untracked.txt", "only untracked\n")
	untracked, err := w.CaptureDelivery(t.Context(), th)
	if err != nil || !untracked[0].Changed {
		t.Fatalf("untracked file not marked changed: %+v err=%v", untracked, err)
	}
	if err := os.Remove(filepath.Join(th.Repositories[0].WorktreePath, "untracked.txt")); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, th.Repositories[0].WorktreePath, "hello.txt", "committed change\n")
	runGit(t, th.Repositories[0].WorktreePath, "add", "hello.txt")
	runGit(t, th.Repositories[0].WorktreePath, "commit", "-m", "update hello")
	committed, err := w.CaptureDelivery(t.Context(), th)
	if err != nil || !committed[0].Changed || committed[0].Head == committed[0].BaseHead {
		t.Fatalf("committed change not marked changed: %+v err=%v", committed, err)
	}
}

func TestThreadDeliveryCapturesExecutableFilesWithGroupOtherBits(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	src := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo")
	script := filepath.Join(src, "scripts", "check.py")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, src, "scripts/check.py", "#!/usr/bin/env python3\nprint('ok')\n")
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, src, "add", "scripts/check.py")
	runGit(t, src, "commit", "-m", "add executable script")

	th := preparedThread(t, w, seed)
	wtScript := filepath.Join(th.Repositories[0].WorktreePath, "scripts", "check.py")
	// 模拟 NFS 共享目录上的 0770 权限（owner+group 可执行位）。
	if err := os.Chmod(wtScript, 0o770); err != nil {
		t.Fatal(err)
	}
	clean, err := w.CaptureDelivery(t.Context(), th)
	if err != nil || clean[0].Changed {
		t.Fatalf("executable file capture failed=%+v err=%v", clean, err)
	}
	if err := os.Chmod(wtScript, 0o644); err != nil {
		t.Fatal(err)
	}
	chmoded, err := w.CaptureDelivery(t.Context(), th)
	if err != nil || !chmoded[0].Changed {
		t.Fatalf("chmod change not marked changed: %+v err=%v", chmoded, err)
	}
}
