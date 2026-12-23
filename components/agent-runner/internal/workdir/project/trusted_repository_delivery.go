package project

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

// deliveryPaths 使用私有且已校验的 Git 元数据解释源工作树的 ignore 规则。
// 不让 Git 加载源仓库 config、hooks、filter 或外部可执行文件。
func (r *trustedRepositoryReader) deliveryPaths(ctx context.Context) ([]string, map[string]bool, error) {
	tracked, err := r.deliveryGitPaths(ctx, "--cached")
	if err != nil {
		return nil, nil, err
	}
	others, err := r.deliveryGitPaths(ctx, "--others", "--exclude-standard")
	if err != nil {
		return nil, nil, err
	}
	trackedSet := make(map[string]bool, len(tracked))
	all := make(map[string]bool, len(tracked)+len(others))
	for _, name := range tracked {
		trackedSet[name], all[name] = true, true
	}
	for _, name := range others {
		all[name] = true
	}
	if len(all) > trustedRepositoryMaxEntries {
		return nil, nil, errRepositoryReadRestricted
	}
	paths := make([]string, 0, len(all))
	for name := range all {
		paths = append(paths, name)
	}
	slices.Sort(paths)
	return paths, trackedSet, nil
}

func (r *trustedRepositoryReader) deliveryGitPaths(parent context.Context, flags ...string) ([]string, error) {
	data, err := r.gitListedPaths(parent, flags...)
	if err != nil {
		return nil, err
	}
	return parseDeliveryPaths(data)
}

func (r *trustedRepositoryReader) gitListedPaths(parent context.Context, flags ...string) ([]byte, error) {
	args := append([]string{"ls-files", "-z"}, flags...)
	args = append(args, "--")
	ctx, cancel := context.WithTimeout(parent, repositoryCommandTimeout)
	defer cancel()
	cmd, err := r.commandIn(ctx, r.original, args)
	if err != nil {
		return nil, err
	}
	var output, stderr limitedRepositoryOutput
	cmd.Stdout, cmd.Stderr = &output, &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.overflow || stderr.overflow {
		return nil, errRepositoryReadRestricted
	}
	if err != nil {
		return nil, errRepositoryReadConflict
	}
	data := output.Bytes()
	if len(data) > 0 && data[len(data)-1] != 0 {
		return nil, errRepositoryReadConflict
	}
	return data, nil
}

func parseDeliveryPaths(data []byte) ([]string, error) {
	paths := []string{}
	for raw := range bytes.SplitSeq(bytes.TrimSuffix(data, []byte{0}), []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		name := string(raw)
		if !validSessionFilePath(name) {
			return nil, errRepositoryReadRestricted
		}
		paths = append(paths, name)
	}
	return paths, nil
}

func (r *trustedRepositoryReader) copyDeliveryFiles(ctx context.Context, source *safefs.Root, copier *trustedRepositoryCopy) error {
	paths, tracked, err := r.deliveryPaths(ctx)
	if err != nil {
		return err
	}
	private, err := os.OpenRoot(r.directory)
	if err != nil {
		return err
	}
	defer func() { _ = private.Close() }()
	original, err := os.OpenRoot(r.original)
	if err != nil {
		return err
	}
	defer func() { _ = original.Close() }()
	for _, name := range paths {
		if err := r.copyDeliveryEntry(source, original, private, copier, name, tracked[name]); err != nil {
			return err
		}
	}
	return nil
}

func (r *trustedRepositoryReader) copyDeliveryEntry(source *safefs.Root, original, private *os.Root, copier *trustedRepositoryCopy, name string, tracked bool) error {
	if err := copier.checkBudget(); err != nil {
		return fmt.Errorf("budget %s: %w", name, err)
	}
	info, skip, err := deliveryFileInfo(source, original, name, tracked)
	if err != nil || skip {
		return err
	}
	if err := private.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	switch {
	case info.Mode().IsRegular():
		if err := copier.file(source, name, private, false); err != nil {
			return fmt.Errorf("copy %s: %w", name, err)
		}
	case info.Mode()&os.ModeSymlink != 0:
		return r.copyDeliveryLink(original, copier, name, info)
	default:
		return fmt.Errorf("unsupported file %s: %w", name, errRepositoryReadRestricted)
	}
	return nil
}

func deliveryFileInfo(source *safefs.Root, original *os.Root, name string, tracked bool) (fs.FileInfo, bool, error) {
	if err := source.Pin(name); err != nil {
		if errors.Is(err, fs.ErrNotExist) && tracked {
			return nil, true, nil
		}
		return nil, false, errors.Join(errRepositoryReadConflict, err)
	}
	info, err := original.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) && tracked {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, errors.Join(errRepositoryReadConflict, err)
	}
	return info, false, nil
}

func (r *trustedRepositoryReader) copyDeliveryLink(original *os.Root, copier *trustedRepositoryCopy, name string, info fs.FileInfo) error {
	link, err := original.Readlink(name)
	if err != nil {
		return fmt.Errorf("read delivery link %s: %w", name, err)
	}
	if len(link) > maxThreadFileBytes {
		return errRepositoryReadRestricted
	}
	if current, err := original.Lstat(name); err != nil || !trustedFileUnchanged(info, current) {
		return errRepositoryReadConflict
	}
	copier.bytes += int64(len(link))
	if err := copier.checkBudget(); err != nil {
		return fmt.Errorf("link budget %s: %w", name, err)
	}
	return os.Symlink(link, filepath.Join(r.directory, filepath.FromSlash(name)))
}

// deliverySourceUnchanged 保证私有副本中的 Git 元数据、路径集合和文件内容
// 在捕获结束时仍与源一致；外部进程写入不会混成一个可验收版本。
func (r *trustedRepositoryReader) deliverySourceUnchanged(ctx context.Context, captured []string) error {
	if err := r.deliveryMetadataUnchanged(ctx); err != nil {
		return fmt.Errorf("delivery metadata changed: %w", err)
	}
	paths, _, err := r.deliveryPaths(ctx)
	if err != nil {
		return err
	}
	if !slices.Equal(paths, captured) {
		return fmt.Errorf("delivery paths changed: %w", errRepositoryReadConflict)
	}
	actual, err := deliveryTreeDigest(ctx, r.original, paths)
	if err != nil {
		return err
	}
	expected, err := deliveryTreeDigest(ctx, r.directory, paths)
	if err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("delivery content changed: %w", errRepositoryReadConflict)
	}
	if err := r.deliveryMetadataUnchanged(ctx); err != nil {
		return fmt.Errorf("delivery metadata changed after content verification: %w", err)
	}
	newPaths, _, err := r.deliveryPaths(ctx)
	if err != nil {
		return err
	}
	if !slices.Equal(paths, newPaths) {
		return fmt.Errorf("delivery paths changed after content verification: %w", errRepositoryReadConflict)
	}
	return nil
}

func (r *trustedRepositoryReader) deliveryMetadataUnchanged(ctx context.Context) error {
	checks, err := r.deliveryMetadataChecks()
	if err != nil {
		return err
	}
	for _, check := range checks {
		current, err := metadataFileFingerprint(ctx, check.source, check.name)
		if err != nil {
			return fmt.Errorf("%s: %w", check.name, err)
		}
		if current != r.deliveryMetadata[check.source+"/"+check.name] {
			return fmt.Errorf("%s: %w", check.name, errRepositoryReadConflict)
		}
	}
	return nil
}

type metadataFingerprint struct {
	digest  [32]byte
	present bool
}

type deliveryMetadataCheck struct{ source, private, name string }

func (r *trustedRepositoryReader) captureDeliveryMetadata(ctx context.Context) error {
	checks, err := r.deliveryMetadataChecks()
	if err != nil {
		return err
	}
	r.deliveryMetadata = make(map[string]metadataFingerprint, len(checks))
	for _, check := range checks {
		value, err := metadataFileFingerprint(ctx, check.private, check.name)
		if err != nil {
			return err
		}
		r.deliveryMetadata[check.source+"/"+check.name] = value
	}
	return nil
}

func (r *trustedRepositoryReader) deliveryMetadataChecks() ([]deliveryMetadataCheck, error) {
	privateHEAD, err := os.ReadFile(filepath.Join(r.gitDirectory, "HEAD"))
	if err != nil {
		return nil, err
	}
	checks := []deliveryMetadataCheck{
		{r.sourceGit, r.gitDirectory, "HEAD"},
		{r.sourceGit, r.gitDirectory, "index"},
		{r.sourceCommon, r.gitDirectory, "packed-refs"},
		{r.sourceCommon, r.gitDirectory, "info/exclude"},
	}
	if ref, ok := strings.CutPrefix(strings.TrimSpace(string(privateHEAD)), "ref: "); ok {
		if !trustedRefName(ref) {
			return nil, errRepositoryReadRestricted
		}
		checks = append(checks, deliveryMetadataCheck{r.sourceCommon, r.gitDirectory, ref})
	}
	return checks, nil
}

func metadataFileFingerprint(ctx context.Context, directory, name string) (metadataFingerprint, error) {
	root, err := safefs.OpenReadOnlyMetadata(directory)
	if err != nil {
		return metadataFingerprint{}, err
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return metadataFingerprint{}, nil
	}
	if err != nil {
		return metadataFingerprint{}, err
	}
	defer func() { _ = file.Close() }()
	return readMetadataFingerprint(ctx, root, file, name)
}

func readMetadataFingerprint(ctx context.Context, root *safefs.Root, file *os.File, name string) (metadataFingerprint, error) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > trustedRepositoryMaxBytes {
		return metadataFingerprint{}, errRepositoryReadRestricted
	}
	hash := sha256.New()
	count, err := io.Copy(hash, io.LimitReader(&trustedContextReader{ctx: ctx, reader: file}, info.Size()+1))
	if err != nil {
		return metadataFingerprint{}, err
	}
	if count != info.Size() {
		return metadataFingerprint{}, errRepositoryReadConflict
	}
	if current, err := file.Stat(); err != nil || !trustedFileUnchanged(info, current) {
		return metadataFingerprint{}, errRepositoryReadConflict
	}
	if current, err := root.Lstat(name); err != nil || !trustedFileUnchanged(info, current) {
		return metadataFingerprint{}, errRepositoryReadConflict
	}
	return metadataFingerprint{digest: [32]byte(hash.Sum(nil)), present: true}, nil
}
