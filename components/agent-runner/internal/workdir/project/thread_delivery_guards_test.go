package project

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

// HEAD被移除或base不存在时拒绝输出貌似完整的仓库证据。
func TestDeliveryRepositoryRejectsMissingHeadAndBase(t *testing.T) {
	t.Parallel()
	w, seed := threadWorkspaceFixture(t, "repo")
	th := preparedThread(t, w, seed)
	repo := th.Repositories[0]
	bad := repo
	bad.Head = "0000000000000000000000000000000000000000"
	if _, err := w.captureRepository(t.Context(), th, bad); err == nil {
		t.Fatal("unknown base accepted")
	}
	bad.WorktreePath = filepath.Join(w.root, "absent")
	if _, err := w.captureRepository(t.Context(), th, bad); err == nil {
		t.Fatal("missing worktree accepted")
	}
	runGit(t, repo.WorktreePath, "update-ref", "-d", "HEAD")
	if _, err := w.captureRepository(t.Context(), th, repo); err == nil {
		t.Fatal("missing HEAD accepted")
	}
}

// 内容摘要遵守文件与总字节预算；非regular、消失文件和已取消读取不形成快照。
func TestDeliveryTreeRejectsBudgetsAndInvalidFiles(t *testing.T) {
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
	if _, err = hashDeliveryFile(readRoot, sha256.New(), "missing"); err == nil {
		t.Fatal("missing file accepted")
	}
	if _, err = hashDeliveryFile(readRoot, sha256.New(), "."); err == nil {
		t.Fatal("directory accepted")
	}
	file, err := root.Create("large")
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(maxThreadFileBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if _, err = hashDeliveryFile(readRoot, sha256.New(), "large"); err == nil {
		t.Fatal("oversized file accepted")
	}
	if _, err = deliveryTreeDigest(t.Context(), directory, []string{"large"}); err == nil {
		t.Fatal("oversized tree accepted")
	}
	if _, err = deliveryTreeDigest(t.Context(), filepath.Join(directory, "missing"), []string{"large"}); err == nil {
		t.Fatal("missing root accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = deliveryTreeDigest(ctx, directory, []string{"large"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled capture=%v", err)
	}
	if err = root.WriteFile("small", []byte("evidence"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = hashDeliveryFile(readRoot, rejectDeliveryOutput{}, "small"); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("failed evidence sink=%v", err)
	}
}

type rejectDeliveryOutput struct{}

func (rejectDeliveryOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
