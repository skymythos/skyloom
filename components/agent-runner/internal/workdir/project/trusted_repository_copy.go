package project

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

type trustedRepositoryCopy struct {
	ctx          context.Context
	entries      int
	bytes        int64
	sha256       bool
	visiblePaths map[string]bool
}

func (r *trustedRepositoryReader) copy(ctx context.Context, source *safefs.Root, layout trustedGitLayout, mode trustedRepositoryReadMode) error {
	for _, directory := range []string{r.directory, r.gitDirectory, filepath.Join(r.gitDirectory, "objects"), filepath.Join(r.gitDirectory, "refs")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return err
		}
	}
	copier := &trustedRepositoryCopy{ctx: ctx}
	if err := r.copyRepositoryMetadata(copier, layout); err != nil {
		return err
	}
	if mode == trustedRepositoryMetadata {
		return nil
	}
	if mode == trustedRepositoryDelivery {
		if err := r.captureDeliveryMetadata(ctx); err != nil {
			return fmt.Errorf("capture metadata baseline: %w", err)
		}
		if err := r.copyDeliveryFiles(ctx, source, copier); err != nil {
			return fmt.Errorf("copy delivery files: %w", err)
		}
		return nil
	}
	return r.copyInspectionFiles(ctx, source, copier)
}

func (r *trustedRepositoryReader) copyRepositoryMetadata(copier *trustedRepositoryCopy, layout trustedGitLayout) error {
	common, err := safefs.OpenReadOnlyMetadata(layout.common)
	if err != nil {
		return err
	}
	defer func() { _ = common.Close() }()
	if err := copier.tree(common, r.gitDirectory, true); err != nil {
		return err
	}
	if err := r.copyLinkedMetadata(copier, layout); err != nil {
		return err
	}

	config := "[core]\nrepositoryformatversion = 0\nbare = false\nfilemode = true\n[protocol]\nallow = never\n[maintenance]\nauto = false\n[gc]\nauto = 0\n"
	if copier.sha256 {
		config = strings.Replace(config, "repositoryformatversion = 0", "repositoryformatversion = 1", 1) + "[extensions]\nobjectFormat = sha256\n"
	}
	if err := os.WriteFile(filepath.Join(r.gitDirectory, "config"), []byte(config), 0o600); err != nil {
		return err
	}
	return nil
}

func (r *trustedRepositoryReader) copyLinkedMetadata(copier *trustedRepositoryCopy, layout trustedGitLayout) error {
	if layout.git == layout.common {
		return nil
	}
	metadata, err := safefs.OpenReadOnlyMetadata(layout.git)
	if err != nil {
		return err
	}
	defer func() { _ = metadata.Close() }()
	destination, err := os.OpenRoot(r.gitDirectory)
	if err != nil {
		return err
	}
	defer func() { _ = destination.Close() }()
	if err := destination.Remove("index"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := copier.file(metadata, "HEAD", destination, true); err != nil {
		return err
	}
	if err := copier.file(metadata, "index", destination, true); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return nil
}

func (c *trustedRepositoryCopy) tree(source *safefs.Root, target string, metadata bool) error {
	destination, err := os.OpenRoot(target)
	if err != nil {
		return err
	}
	defer func() { _ = destination.Close() }()
	return c.directory(source, destination, ".", metadata, 0)
}

// 分批读取目录，预算超限前不把攻击者的完整目录列表加载到内存。
func (c *trustedRepositoryCopy) directory(source *safefs.Root, target *os.Root, name string, metadata bool, depth int) error {
	if depth > 128 {
		return errRepositoryReadRestricted
	}
	if err := c.checkBudget(); err != nil {
		return err
	}
	directory, err := source.Open(name)
	if err != nil {
		return errors.Join(errRepositoryReadConflict, err)
	}
	defer func() { _ = directory.Close() }()
	before, err := directory.Stat()
	if err != nil {
		return err
	}
	if err := c.readDirectory(source, target, name, directory, metadata, depth); err != nil {
		return err
	}
	return trustedCopiedFileUnchanged(source, directory, name, before)
}

func (c *trustedRepositoryCopy) readDirectory(source *safefs.Root, target *os.Root, name string, directory *os.File, metadata bool, depth int) error {
	for {
		entries, err := directory.ReadDir(128)
		for _, entry := range entries {
			if err := c.entry(source, target, path.Join(name, entry.Name()), entry, metadata, depth); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errors.Join(errRepositoryReadConflict, err)
		}
		if err := c.ctx.Err(); err != nil {
			return err
		}
	}
}

func (c *trustedRepositoryCopy) entry(source *safefs.Root, target *os.Root, name string, entry fs.DirEntry, metadata bool, depth int) error {
	if err := c.checkBudget(); err != nil {
		return err
	}
	if !metadata && c.visiblePaths != nil && !c.inspectionVisible(name) {
		return nil
	}
	if entry.Type()&os.ModeSymlink != 0 && trustedCopySymlinkRelevant(name, metadata) {
		return errRepositoryReadRestricted
	}
	if !trustedCopyAllowed(name, entry.IsDir(), metadata) {
		return nil
	}
	if !entry.IsDir() {
		return c.file(source, name, target, metadata)
	}
	if err := target.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return c.directory(source, target, name, metadata, depth+1)
}

func (c *trustedRepositoryCopy) inspectionVisible(name string) bool {
	if _, ok := c.visiblePaths[name]; ok {
		return true
	}
	for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
		if c.visiblePaths[parent] {
			return true
		}
	}
	return false
}

func trustedCopySymlinkRelevant(name string, metadata bool) bool {
	return trustedCopyAllowed(name, false, metadata) || trustedCopyAllowed(name, true, metadata)
}

func trustedCopyAllowed(name string, directory, metadata bool) bool {
	if metadata {
		return trustedMetadataAllowed(name, directory)
	}
	if name == "." {
		return true
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".git" || part == ".fusion" {
			return false
		}
	}
	return true
}

func (c *trustedRepositoryCopy) checkBudget() error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	c.entries++
	if c.entries > trustedRepositoryMaxEntries || c.bytes > trustedRepositoryMaxBytes {
		return errRepositoryReadRestricted
	}
	return nil
}

func (c *trustedRepositoryCopy) file(source *safefs.Root, name string, destination *os.Root, metadata bool) error {
	input, err := source.Open(name)
	if err != nil {
		return errors.Join(errRepositoryReadConflict, err)
	}
	defer func() { _ = input.Close() }()
	before, err := input.Stat()
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Size() > trustedRepositoryMaxBytes-c.bytes {
		return errRepositoryReadRestricted
	}
	c.bytes += before.Size()
	if err := c.checkBudget(); err != nil {
		return err
	}
	output, err := destination.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600|before.Mode().Perm()&0o100)
	if err != nil {
		return err
	}
	copyErr := c.copyContent(input, output, name, metadata, before.Size())
	closeErr := output.Close()
	if copyErr != nil || closeErr != nil {
		return errors.Join(copyErr, closeErr)
	}
	return trustedCopiedFileUnchanged(source, input, name, before)
}

func trustedCopiedFileUnchanged(source *safefs.Root, input *os.File, name string, before fs.FileInfo) error {
	after, err := input.Stat()
	if err != nil || !trustedFileUnchanged(before, after) {
		return errRepositoryReadConflict
	}
	current, err := source.Lstat(name)
	if err != nil || !trustedFileUnchanged(before, current) {
		return errRepositoryReadConflict
	}
	return nil
}

func trustedFileUnchanged(before, after fs.FileInfo) bool {
	return after != nil && os.SameFile(before, after) && before.Size() == after.Size() && before.Mode() == after.Mode() && before.ModTime().Equal(after.ModTime())
}

func (c *trustedRepositoryCopy) copyContent(input *os.File, output io.Writer, name string, metadata bool, size int64) error {
	if metadata && (name == "HEAD" || name == "packed-refs" || strings.HasPrefix(name, "refs/")) {
		data, err := readTrustedLimited(input, min(size, 8<<20))
		if err != nil {
			return err
		}
		if err := validateTrustedMetadata(name, data); err != nil {
			return err
		}
		c.sha256 = c.sha256 || trustedMetadataSHA256(name, data)
		_, err = output.Write(data)
		return err
	}
	written, err := io.Copy(output, io.LimitReader(&trustedContextReader{ctx: c.ctx, reader: input}, size+1))
	if err != nil {
		return err
	}
	if written != size {
		return errRepositoryReadConflict
	}
	return nil
}

type trustedContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *trustedContextReader) Read(value []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(value)
}

func readTrustedLimited(reader io.Reader, maximum int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maximum+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maximum {
		return nil, errRepositoryReadRestricted
	}
	return data, nil
}
