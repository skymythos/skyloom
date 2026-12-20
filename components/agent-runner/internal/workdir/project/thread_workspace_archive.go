package project

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const maxThreadSnapshotBytes int64 = 256 << 20
const maxThreadFileBytes = 32 << 20
const maxThreadSnapshotEntries = 100000

type threadRepositoryArchive struct {
	Changes sessionRepositoryChangesResponse         `json:"changes"`
	Diffs   map[string]sessionRepositoryDiffResponse `json:"diffs"`
}

func (w *ThreadWorkspace) preflightCleanup(ctx context.Context, manifest threadManifest, discard bool) error {
	for _, repo := range manifest.Thread.Repositories {
		removed, err := w.alreadyRemoved(ctx, manifest, repo)
		if err != nil {
			return err
		}
		if removed {
			continue
		}
		dirty, err := w.repositoryDirty(ctx, manifest.Thread, repo)
		if err != nil {
			return err
		}
		if dirty && !discard {
			return conversations.ErrConflict
		}
	}
	return nil
}

func (w *ThreadWorkspace) repositoryDirty(ctx context.Context, thread api.Thread, repo api.ThreadRepository) (bool, error) {
	if err := w.verifyRegistered(ctx, thread, repo); err != nil {
		return false, err
	}
	reader, err := newTrustedRepositoryReader(ctx, repo.WorktreePath, w.root)
	if err != nil {
		return false, err
	}
	defer func() { _ = reader.Close() }()
	head, err := reader.Run(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return false, err
	}
	files, truncated, err := readTrustedRepositoryChanges(ctx, reader, strings.TrimSpace(string(head)))
	if err != nil {
		return false, err
	}
	if truncated {
		return false, errRepositoryReadRestricted
	}
	return len(files) != 0, nil
}

func (w *ThreadWorkspace) archive(ctx context.Context, manifest threadManifest) error {
	root, err := w.openState(manifest.Thread, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	identity := []byte(manifest.Thread.ID + "\n" + manifest.Thread.Name)
	complete, err := threadArchiveComplete(root, identity)
	if err != nil || complete {
		return err
	}
	if err = w.buildArchive(ctx, manifest, root, identity); err != nil {
		return err
	}
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func threadArchiveComplete(root *os.Root, identity []byte) (bool, error) {
	complete, err := root.ReadFile("archive/.complete")
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if string(complete) != string(identity) {
		return false, conversations.ErrConflict
	}
	return true, nil
}

func (w *ThreadWorkspace) buildArchive(ctx context.Context, manifest threadManifest, root *os.Root, identity []byte) error {
	if err := root.RemoveAll("archive.pending"); err != nil {
		return err
	}
	if err := root.MkdirAll("archive.pending/files", 0o700); err != nil {
		return err
	}
	if err := root.MkdirAll("archive.pending/repositories/paths", 0o700); err != nil {
		return err
	}
	budget := &threadArchiveBudget{remaining: w.archiveLimit}
	target := filepath.Join(root.Name(), "archive.pending", "files")
	if err := copyThreadTreeBudget(ctx, manifest.Thread.RootPath, target, true, budget); err != nil {
		return err
	}
	for _, repo := range manifest.Thread.Repositories {
		if err := w.archiveRepositoryBudget(ctx, root, manifest.Thread, repo, budget); err != nil {
			return err
		}
	}
	if err := budget.take(int64(len(identity))); err != nil {
		return err
	}
	if err := writeThreadSyncedFile(root, "archive.pending/.complete", identity); err != nil {
		return err
	}
	return root.Rename("archive.pending", "archive")
}

func (w *ThreadWorkspace) removeRegistered(ctx context.Context, manifest *threadManifest, discard bool) error {
	for _, repo := range manifest.Thread.Repositories {
		if err := w.removeRepository(ctx, *manifest, repo, discard); err != nil {
			return err
		}
		manifest.Removed[threadRepositoryKey(repo)] = true
		if err := w.saveManifest(*manifest); err != nil {
			return err
		}
	}
	return nil
}

func (w *ThreadWorkspace) removeRepository(ctx context.Context, manifest threadManifest, repo api.ThreadRepository, discard bool) error {
	removed, err := w.alreadyRemoved(ctx, manifest, repo)
	if err != nil || removed {
		return err
	}
	if err = w.verifyRegistered(ctx, manifest.Thread, repo); err != nil {
		return err
	}
	filters, err := threadFilterOverrides(ctx, repo.WorktreePath)
	if err != nil {
		return err
	}
	args := append(filters, "worktree", "remove")
	if discard {
		args = append(args, "--force")
	}
	args = append(args, "--", repo.WorktreePath)
	return runThreadGit(ctx, w.sourceRepository(manifest.Thread, repo), args...)
}

func writeThreadSyncedFile(root *os.Root, name string, content []byte) error {
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(content)
	return errors.Join(writeErr, file.Sync(), file.Close())
}

type threadCopy struct {
	ctx            context.Context
	source, target *os.Root
	budget         *threadArchiveBudget
	entries        int
	skipGit        bool
}

func copyThreadTree(ctx context.Context, source, target string, skipGit bool) error {
	return copyThreadTreeBudget(ctx, source, target, skipGit, &threadArchiveBudget{remaining: maxThreadSnapshotBytes})
}

func copyThreadTreeBudget(ctx context.Context, source, target string, skipGit bool, budget *threadArchiveBudget) error {
	input, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	output, err := os.OpenRoot(target)
	if err != nil {
		return err
	}
	defer func() { _ = output.Close() }()
	copy := threadCopy{ctx: ctx, source: input, target: output, skipGit: skipGit, budget: budget}
	return fs.WalkDir(input.FS(), ".", copy.visit)
}

func (c *threadCopy) visit(name string, entry fs.DirEntry, walkErr error) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if walkErr != nil {
		return walkErr
	}
	c.entries++
	if c.entries > maxThreadSnapshotEntries {
		return errThreadArchiveBudget
	}
	if name == "." {
		return nil
	}
	if skip, err := skipThreadGitEntry(name, entry, c.skipGit); skip {
		return err
	}
	if entry.Type()&os.ModeSymlink != 0 || !validSessionFilePath(name) {
		return errRepositoryReadRestricted
	}
	if entry.IsDir() {
		return c.target.MkdirAll(name, 0o750)
	}
	return c.file(name)
}

func skipThreadGitEntry(name string, entry fs.DirEntry, skipGit bool) (bool, error) {
	if !skipGit || path.Base(name) != ".git" {
		return false, nil
	}
	if entry.IsDir() {
		return true, fs.SkipDir
	}
	return true, nil
}

func validThreadCopyFile(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Size() <= maxThreadFileBytes
}

func sameThreadCopyFile(before, after os.FileInfo, size int64) bool {
	return size == before.Size() && os.SameFile(before, after) && after.ModTime().Equal(before.ModTime()) && after.Size() == before.Size()
}

func openThreadCopySource(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if info.Size() > maxThreadFileBytes {
		return nil, nil, errThreadArchiveBudget
	}
	if !validThreadCopyFile(info) {
		return nil, nil, errRepositoryReadRestricted
	}
	input, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := input.Stat()
	if err != nil || !os.SameFile(info, opened) {
		_ = input.Close()
		return nil, nil, errRepositoryReadConflict
	}
	return input, info, nil
}

func (c *threadCopy) file(name string) error {
	input, info, err := openThreadCopySource(c.source, name)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	if err = c.budget.take(info.Size()); err != nil {
		return err
	}
	output, err := c.target.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm()&0o750)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(output, io.LimitReader(input, maxThreadFileBytes+1))
	err = errors.Join(copyErr, output.Sync(), output.Close())
	if err != nil {
		return err
	}
	after, err := c.source.Lstat(name)
	if err != nil || !sameThreadCopyFile(info, after, n) {
		return errRepositoryReadConflict
	}
	return nil
}

func (w *ThreadWorkspace) readRepositoryArchive(thread api.Thread, name string) (threadRepositoryArchive, error) {
	if !validSessionFilePath(name) {
		return threadRepositoryArchive{}, conversations.ErrInvalid
	}
	root, err := w.openState(thread, false)
	if err != nil {
		return threadRepositoryArchive{}, err
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open("archive/repositories/" + threadRepositoryArchiveName(name) + ".json")
	if err != nil {
		return threadRepositoryArchive{}, err
	}
	defer func() { _ = file.Close() }()
	archive, err := decodeThreadRepositoryArchive(file, maxThreadSnapshotBytes)
	if err != nil {
		return archive, err
	}
	if archive.Changes.Repository.Path != name {
		return archive, conversations.ErrConflict
	}
	return archive, nil
}
