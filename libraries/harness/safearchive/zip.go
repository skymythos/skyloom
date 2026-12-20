// Package safearchive 提供带 ZipSlip 防护、符号链接拦截和解压体积上限的安全 ZIP 读取与解包能力。
package safearchive

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

var (
	// ErrInvalidArchive 表示归档损坏或无法按 ZIP 打开。
	ErrInvalidArchive = errors.New("invalid zip archive")
	// ErrTooManyEntries 表示 ZIP 条目数超出配置上限。
	ErrTooManyEntries = errors.New("zip entry count exceeds limit")
	// ErrInvalidEntryPath 表示 ZIP 条目包含空路径、绝对路径或路径穿越。
	ErrInvalidEntryPath = errors.New("invalid zip entry path")
	// ErrUnsafeEntry 表示 ZIP 条目包含符号链接等不安全文件类型。
	ErrUnsafeEntry = errors.New("unsafe zip entry")
	// ErrSizeLimitExceeded 表示 ZIP 解压后的单文件或总字节数超出预算。
	ErrSizeLimitExceeded = errors.New("zip extracted size exceeds limit")
)

const defaultMaxUnboundedEntryBytes int64 = 256 << 20

// ZipLimits 约束 ZIP 读取和解包的条目数与字节预算；零值字段表示不单独限制该维度。
type ZipLimits struct {
	MaxEntries     int
	MaxFileBytes   int64
	MaxTotalBytes  int64
	RejectSymlinks bool
	PreserveExec   bool
}

// ZipFile 表示经过路径与大小校验后读入内存的单个普通文件条目。
type ZipFile struct {
	Path string
	Mode fs.FileMode
	Data []byte
}

// CleanRelativePath 规范化 ZIP 条目路径并拒绝绝对路径、Windows 盘符或任何路径穿越。
func CleanRelativePath(name string) (string, bool) {
	normalized := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	if normalized == "" || strings.HasPrefix(normalized, "/") || strings.ContainsRune(normalized, '\x00') {
		return "", false
	}
	cleaned := path.Clean(normalized)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	if !filepath.IsLocal(filepath.FromSlash(cleaned)) {
		return "", false
	}
	return cleaned, true
}

// ReadZipBytes 从内存字节切片读取全部普通文件并执行 ZipSlip 与大小上限校验。
func ReadZipBytes(ctx context.Context, raw []byte, limits ZipLimits) ([]ZipFile, error) {
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidArchive, err)
	}
	return ReadZipReader(ctx, reader, limits)
}

// ReadZipReader 从已打开的 zip.Reader 读取全部普通文件并执行 ZipSlip、符号链接与体积上限校验。
func ReadZipReader(ctx context.Context, reader *zip.Reader, limits ZipLimits) ([]ZipFile, error) {
	if reader == nil {
		return nil, ErrInvalidArchive
	}
	if limits.MaxEntries > 0 && len(reader.File) > limits.MaxEntries {
		return nil, fmt.Errorf("%w: %d > %d", ErrTooManyEntries, len(reader.File), limits.MaxEntries)
	}
	files := make([]ZipFile, 0, len(reader.File))
	var totalBytes int64
	for _, entry := range reader.File {
		file, include, nextTotal, err := readZipEntry(ctx, entry, limits, totalBytes)
		if err != nil {
			return nil, err
		}
		totalBytes = nextTotal
		if include {
			files = append(files, file)
		}
	}
	return files, nil
}

func readZipEntry(ctx context.Context, entry *zip.File, limits ZipLimits, totalBytes int64) (ZipFile, bool, int64, error) {
	if ctx != nil && ctx.Err() != nil {
		return ZipFile{}, false, totalBytes, ctx.Err()
	}
	if limits.RejectSymlinks && entry.Mode()&os.ModeSymlink != 0 {
		return ZipFile{}, false, totalBytes, fmt.Errorf("%w: symlink %q", ErrUnsafeEntry, entry.Name)
	}
	if entry.FileInfo().IsDir() {
		return ZipFile{}, false, totalBytes, nil
	}
	rel, ok := CleanRelativePath(entry.Name)
	if !ok {
		return ZipFile{}, false, totalBytes, fmt.Errorf("%w %q", ErrInvalidEntryPath, entry.Name)
	}
	data, nextTotal, err := readBoundedEntry(entry, limits, totalBytes)
	if err != nil {
		return ZipFile{}, false, totalBytes, err
	}
	return ZipFile{Path: rel, Mode: entry.Mode(), Data: data}, true, nextTotal, nil
}

// ExtractZipToDir 在 os.OpenRoot 隔离下将 ZIP 文件安全解包到目标目录。
func ExtractZipToDir(ctx context.Context, source, destination string, limits ZipLimits) error {
	reader, err := zip.OpenReader(source)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	if limits.MaxEntries > 0 && len(reader.File) > limits.MaxEntries {
		return fmt.Errorf("%w: %d > %d", ErrTooManyEntries, len(reader.File), limits.MaxEntries)
	}
	if err := os.MkdirAll(destination, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return extractEntriesToRoot(ctx, &reader.Reader, root, limits)
}

func extractEntriesToRoot(ctx context.Context, reader *zip.Reader, root *os.Root, limits ZipLimits) error {
	var totalBytes int64
	for _, entry := range reader.File {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if limits.RejectSymlinks && entry.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q", ErrUnsafeEntry, entry.Name)
		}
		rel, ok := CleanRelativePath(entry.Name)
		if !ok {
			return fmt.Errorf("%w %q", ErrInvalidEntryPath, entry.Name)
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		written, err := writeEntryToRoot(entry, root, filepath.FromSlash(rel), limits, totalBytes)
		if err != nil {
			return err
		}
		totalBytes += written
	}
	return nil
}

// OpenMatchingZipEntry 在校验路径和文件类型后打开 ZIP 中首个匹配的文件流及清理函数。
func OpenMatchingZipEntry(raw []byte, match func(cleanRel string, entry *zip.File) bool) (io.ReadCloser, bool, error) {
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, false, err
	}
	for _, entry := range reader.File {
		if entry.FileInfo().IsDir() || entry.Mode()&os.ModeSymlink != 0 {
			continue
		}
		rel, ok := CleanRelativePath(entry.Name)
		if !ok || !match(rel, entry) {
			continue
		}
		rc, openErr := entry.Open()
		if openErr != nil {
			return nil, false, openErr
		}
		return rc, true, nil
	}
	return nil, false, nil
}

func readBoundedEntry(entry *zip.File, limits ZipLimits, priorTotal int64) ([]byte, int64, error) {
	limit := effectiveEntryLimit(limits.MaxFileBytes, limits.MaxTotalBytes, priorTotal)
	if limit < 0 {
		return nil, priorTotal, ErrSizeLimitExceeded
	}
	rc, err := entry.Open()
	if err != nil {
		return nil, priorTotal, err
	}
	defer func() { _ = rc.Close() }()
	if limit == 0 && limits.MaxFileBytes == 0 && limits.MaxTotalBytes == 0 {
		limit = defaultMaxUnboundedEntryBytes
	}
	data, err := safeio.ReadAllLimit(rc, limit)
	if err != nil {
		if errors.Is(err, safeio.ErrLimitExceeded) {
			return nil, priorTotal, ErrSizeLimitExceeded
		}
		return nil, priorTotal, err
	}
	return data, priorTotal + int64(len(data)), nil
}

func writeEntryToRoot(entry *zip.File, root *os.Root, rel string, limits ZipLimits, priorTotal int64) (int64, error) {
	limit := effectiveEntryLimit(limits.MaxFileBytes, limits.MaxTotalBytes, priorTotal)
	if limit < 0 {
		return 0, ErrSizeLimitExceeded
	}
	if err := root.MkdirAll(filepath.Dir(rel), 0o700); err != nil {
		return 0, err
	}
	source, err := entry.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = source.Close() }()
	mode := os.FileMode(0o600)
	if limits.PreserveExec {
		mode |= entry.Mode() & 0o111
	}
	target, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return 0, err
	}
	return copyBoundedAndClose(source, target, limit, limits.MaxFileBytes > 0 || limits.MaxTotalBytes > 0)
}

func copyBoundedAndClose(source io.Reader, target *os.File, limit int64, bounded bool) (int64, error) {
	reader := source
	if bounded {
		reader = io.LimitReader(source, limit+1)
	}
	written, copyErr := io.Copy(target, reader)
	closeErr := target.Close()
	if copyErr != nil {
		return written, copyErr
	}
	if closeErr != nil {
		return written, closeErr
	}
	if bounded && written > limit {
		return written, ErrSizeLimitExceeded
	}
	return written, nil
}

func effectiveEntryLimit(maxFileBytes, maxTotalBytes, priorTotal int64) int64 {
	limit := int64(-1)
	if maxTotalBytes > 0 {
		remaining := maxTotalBytes - priorTotal
		if remaining < 0 {
			return -1
		}
		limit = remaining
	}
	if maxFileBytes > 0 && (limit < 0 || maxFileBytes < limit) {
		limit = maxFileBytes
	}
	if limit < 0 {
		return 0
	}
	return limit
}
