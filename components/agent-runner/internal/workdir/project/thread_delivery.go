package project

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// CaptureDelivery 使用已注册的独立 worktree 私有副本，不在 SQLite 事务内读文件。
// 被复制期间修改、超预算或工作空间不匹配均拒绝，不生成不完整的证据摘要。
func (w *ThreadWorkspace) CaptureDelivery(ctx context.Context, thread api.Thread) ([]api.ThreadRepository, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if thread.State != api.ThreadActive {
		return nil, conversations.ErrConflict
	}
	if err := w.validateRepositories(thread); err != nil {
		return nil, err
	}
	repositories := make([]api.ThreadRepository, 0, len(thread.Repositories))
	for _, repo := range thread.Repositories {
		captured, err := w.captureRepository(ctx, thread, repo)
		if err != nil {
			if errors.Is(err, errRepositoryReadConflict) {
				return nil, errors.Join(conversations.ErrConflict, err)
			}
			return nil, err
		}
		repositories = append(repositories, captured)
	}
	return repositories, nil
}
func (w *ThreadWorkspace) captureRepository(ctx context.Context, thread api.Thread, repo api.ThreadRepository) (api.ThreadRepository, error) {
	reader, err := newTrustedRepositoryDeliveryReader(ctx, repo.WorktreePath, w.root)
	if err != nil {
		return repo, err
	}
	defer func() { _ = reader.Close() }()
	if err := w.verifyDeliveryReader(ctx, reader, thread, repo); err != nil {
		return repo, err
	}
	paths, trackedSet, err := reader.deliveryPaths(ctx)
	if err != nil {
		return repo, err
	}
	head, err := reader.Run(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return repo, err
	}
	diff, err := reader.Run(ctx, "diff", "--raw", "-z", "--no-ext-diff", "--no-textconv", "-M", repo.Head, "--")
	if err != nil {
		return repo, err
	}
	sum, err := deliveryTreeDigest(ctx, reader.Directory(), paths)
	if err != nil {
		return repo, err
	}
	if err := reader.deliverySourceUnchanged(ctx, paths); err != nil {
		return repo, err
	}
	trimmedHead := strings.TrimSpace(string(head))
	hasUntracked := len(paths) > len(trackedSet)
	repo.Changed = trimmedHead != repo.Head || len(bytes.TrimSpace(diff)) > 0 || hasUntracked
	repo.BaseHead, repo.Head = repo.Head, trimmedHead
	repo.ContentDigest = sum
	hashed := sha256.Sum256(diff)
	repo.DiffDigest = hex.EncodeToString(hashed[:])
	return repo, nil
}

func (w *ThreadWorkspace) verifyDeliveryReader(ctx context.Context, reader *trustedRepositoryReader, thread api.Thread, repo api.ThreadRepository) error {
	common := filepath.Join(w.sourceRepository(thread, repo), ".git")
	if reader.sourceCommon != common || reader.sourceGit == common {
		return conversations.ErrConflict
	}
	branch, err := reader.Run(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || strings.TrimSpace(string(branch)) != "skybot/"+thread.Name {
		return conversations.ErrConflict
	}
	return nil
}
func deliveryTreeDigest(ctx context.Context, directory string, paths []string) (string, error) {
	hash := sha256.New()
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	source, err := safefs.OpenReadOnlyMetadata(directory)
	if err != nil {
		return "", err
	}
	defer func() { _ = source.Close() }()
	paths = slices.Clone(paths)
	slices.Sort(paths)
	var total int64
	for _, name := range paths {
		size, err := hashDeliveryEntry(ctx, source, root, hash, name)
		if err != nil {
			return "", err
		}
		total += size
		if total > maxThreadSnapshotBytes {
			return "", errRepositoryReadRestricted
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func hashDeliveryEntry(ctx context.Context, source *safefs.Root, root *os.Root, hash io.Writer, name string) (int64, error) {
	if !validSessionFilePath(name) {
		return 0, errRepositoryReadRestricted
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := source.Pin(name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, errors.Join(errRepositoryReadConflict, err)
	}
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return hashDeliveryLink(root, hash, name, info)
	}
	return hashDeliveryFile(source, hash, name)
}

func hashDeliveryLink(root *os.Root, hash io.Writer, name string, info fs.FileInfo) (int64, error) {
	link, err := root.Readlink(name)
	if err != nil {
		return 0, fmt.Errorf("read delivery link %s: %w", name, err)
	}
	if len(link) > maxThreadFileBytes {
		return 0, errRepositoryReadRestricted
	}
	if _, err := fmt.Fprintf(hash, "%s\x00link\x00%s\x00", name, link); err != nil {
		return 0, err
	}
	if current, err := root.Lstat(name); err != nil || !trustedFileUnchanged(info, current) {
		return 0, errRepositoryReadConflict
	}
	return int64(len(link)), nil
}
func hashDeliveryFile(root *safefs.Root, hash io.Writer, name string) (int64, error) {
	file, err := root.Open(name)
	if err != nil {
		return 0, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errRepositoryReadRestricted
	}
	if info.Size() > maxThreadFileBytes {
		return 0, errRepositoryReadRestricted
	}
	if _, err = fmt.Fprintf(hash, "%s\x00%d\x00%d\x00", name, info.Mode().Perm()&0o100, info.Size()); err != nil {
		return 0, err
	}
	count, err := io.Copy(hash, io.LimitReader(file, maxThreadFileBytes+1))
	if count > maxThreadFileBytes {
		return 0, errRepositoryReadRestricted
	}
	if err != nil {
		return 0, err
	}
	if count != info.Size() {
		return 0, errRepositoryReadConflict
	}
	return count, trustedCopiedFileUnchanged(root, file, name, info)
}
