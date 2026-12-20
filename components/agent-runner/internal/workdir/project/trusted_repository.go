package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

var errRepositoryReadRestricted = errors.New("repository read exceeds safe inspection limits")
var errRepositoryReadConflict = errors.New("repository changed during inspection")

const trustedRepositoryMaxEntries = 100000
const trustedRepositoryMaxBytes int64 = 512 << 20

type trustedRepositoryReadMode uint8

const (
	trustedRepositoryInspection trustedRepositoryReadMode = iota
	trustedRepositoryDelivery
	trustedRepositoryMetadata
)

// trustedRepositoryReader 只在私有副本执行固定 Git builtin，不给 Agent 或终端提供执行能力。
// 副本不是瞬时快照；复制期间观察到源文件变化即返回 conflict。
type trustedRepositoryReader struct {
	original         string
	directory        string
	gitDirectory     string
	sourceGit        string
	sourceCommon     string
	temporary        string
	deliveryMetadata map[string]metadataFingerprint
}

func newTrustedRepositoryReader(parent context.Context, directory, allowedRoot string) (*trustedRepositoryReader, error) {
	return newTrustedRepositoryReaderWithMode(parent, directory, allowedRoot, trustedRepositoryInspection)
}

// newTrustedRepositoryDeliveryReader 仅复制 Git 会交付的路径，避免 ignored 依赖树进入交付预算。
func newTrustedRepositoryDeliveryReader(parent context.Context, directory, allowedRoot string) (*trustedRepositoryReader, error) {
	return newTrustedRepositoryReaderWithMode(parent, directory, allowedRoot, trustedRepositoryDelivery)
}

func newTrustedRepositoryMetadataReader(parent context.Context, directory, allowedRoot string) (*trustedRepositoryReader, error) {
	return newTrustedRepositoryReaderWithMode(parent, directory, allowedRoot, trustedRepositoryMetadata)
}

func newTrustedRepositoryReaderWithMode(parent context.Context, directory, allowedRoot string, mode trustedRepositoryReadMode) (*trustedRepositoryReader, error) {
	directory = trustedRepositorySystemPath(directory)
	allowedRoot = trustedRepositorySystemPath(allowedRoot)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	if !trustedRepositoryWithin(allowedRoot, directory) {
		return nil, errRepositoryReadRestricted
	}
	source, err := safefs.OpenReadOnlyMetadata(directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = source.Close() }()
	layout, err := trustedRepositoryLayout(source, directory, allowedRoot)
	if err != nil {
		return nil, err
	}
	temporary, err := os.MkdirTemp("", "fusion-git-inspect-")
	if err != nil {
		return nil, err
	}
	reader := &trustedRepositoryReader{original: directory, directory: filepath.Join(temporary, "worktree"), gitDirectory: filepath.Join(temporary, "git"), sourceGit: layout.git, sourceCommon: layout.common, temporary: temporary}
	if err := reader.copy(ctx, source, layout, mode); err != nil {
		_ = reader.Close()
		return nil, err
	}
	return reader, nil
}

func (r *trustedRepositoryReader) OriginalDirectory() string { return r.original }
func (r *trustedRepositoryReader) Directory() string         { return r.directory }
func (r *trustedRepositoryReader) Close() error              { return os.RemoveAll(r.temporary) }

func trustedRepositoryWithin(root, candidate string) bool {
	if !filepath.IsAbs(root) || !filepath.IsAbs(candidate) {
		return false
	}
	relative, err := filepath.Rel(trustedRepositorySystemPath(filepath.Clean(root)), trustedRepositorySystemPath(filepath.Clean(candidate)))
	return err == nil && safefsMetadataPath(relative)
}

func safefsMetadataPath(name string) bool {
	if name == "." {
		return true
	}
	return trustedMetadataRelative(filepath.ToSlash(name))
}

// 只规范操作系统拥有的别名；用户目录中的 symlink 仍逐级 nofollow。
func trustedRepositorySystemPath(name string) string {
	if runtime.GOOS != "darwin" {
		return name
	}
	for _, prefix := range []string{"/var", "/tmp"} {
		if name != prefix && !strings.HasPrefix(name, prefix+"/") {
			continue
		}
		target, err := os.Readlink(prefix)
		if err == nil && (target == "private"+prefix || target == "/private"+prefix) {
			return "/private" + name
		}
	}
	return name
}
