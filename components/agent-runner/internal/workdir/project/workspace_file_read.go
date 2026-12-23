package project

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"unicode/utf8"
)

func listWorkspaceFiles(root *os.Root) (sessionFileListResponse, error) {
	files := make([]sessionFile, 0)
	safe, err := safefs.OpenRoot(root)
	if err != nil {
		return sessionFileListResponse{}, err
	}
	defer func() { _ = safe.Close() }()
	err = fs.WalkDir(safe.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		return collectWorkspaceFile(safe, &files, name, entry, walkErr)
	})
	sort.Slice(files, func(i, j int) bool {
		if files[i].Kind != files[j].Kind {
			return files[i].Kind == "directory"
		}
		return files[i].Path < files[j].Path
	})
	return sessionFileListResponse{Files: files}, err
}

func collectWorkspaceFile(safe *safefs.Root, files *[]sessionFile, name string, entry fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		return walkErr
	}
	if name == "." {
		return nil
	}
	if internalEditPath(name) || !safefs.ValidPath(name) || path.Base(name) == ".git" {
		return skipWorkspaceEntry(entry)
	}
	if len(*files) >= 1000 {
		return fs.SkipAll
	}
	if entry.Type()&os.ModeSymlink != 0 {
		return nil
	}
	info, err := safe.Lstat(name)
	if err != nil {
		return err
	}
	if workspaceFileInfo(info) {
		*files = append(*files, describeSessionFile(name, info))
	}
	return nil
}
func skipWorkspaceEntry(entry fs.DirEntry) error {
	if entry.IsDir() {
		return fs.SkipDir
	}
	return nil
}
func workspaceFileInfo(info fs.FileInfo) bool { return info.IsDir() || info.Mode().IsRegular() }
func validWorkspaceRange(name string, offset int64, limit int) bool {
	return validSessionFilePath(name) && offset >= 0 && limit >= 1 && limit <= maxSessionFileChunk
}

// readWorkspaceFile 的 revision 与本次返回的字节来自同一份完整读取。
// 大于上传上限的文件仅提供分块下载，不签发可编辑/引用的完整版本。
func readWorkspaceFile(root *os.Root, name string, offset int64, limit int) (sessionFileReadResponse, error) {
	var result sessionFileReadResponse
	if !validWorkspaceRange(name, offset, limit) {
		return result, errors.New("invalid file range")
	}
	safe, err := safefs.OpenRoot(root)
	if err != nil {
		return result, err
	}
	defer func() { _ = safe.Close() }()
	file, err := safe.Open(name)
	if err != nil {
		return result, os.ErrNotExist
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return result, err
	}
	if !info.Mode().IsRegular() || offset > info.Size() {
		return result, os.ErrNotExist
	}
	result.File = describeSessionFile(name, info)
	if info.Size() <= maxSessionFileUpload {
		return readVersionedWorkspaceFile(file, result, offset, limit)
	}
	content := make([]byte, min(int64(limit), info.Size()-offset))
	n, err := file.ReadAt(content, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return result, err
	}
	result.ContentBase64, result.NextOffset = base64.StdEncoding.EncodeToString(content[:n]), offset+int64(n)
	result.EOF = result.NextOffset == info.Size()
	return result, nil
}

func readVersionedWorkspaceFile(file *os.File, result sessionFileReadResponse, offset int64, limit int) (sessionFileReadResponse, error) {
	before, err := file.Stat()
	if err != nil {
		return result, err
	}
	content, err := io.ReadAll(io.LimitReader(file, maxSessionFileUpload+1))
	if err != nil {
		return result, err
	}
	after, err := file.Stat()
	if err != nil {
		return result, err
	}
	if len(content) > maxSessionFileUpload || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || int64(len(content)) != after.Size() || offset > int64(len(content)) {
		return result, errors.New("file changed during read")
	}
	result.Revision = contentRevision(content)
	result.File.Text = utf8.Valid(content) && bytes.IndexByte(content, 0) < 0
	result.NextOffset = min(offset+int64(limit), int64(len(content)))
	result.ContentBase64 = base64.StdEncoding.EncodeToString(content[offset:result.NextOffset])
	result.EOF = result.NextOffset == int64(len(content))
	return result, nil
}

const (
	maxForkCopyEntries = 1000
	maxForkCopyBytes   = int64(256 << 20)
)

type forkCopyBudget struct {
	entries int
	bytes   int64
}

func copyForkedSessionFiles(ctx context.Context, workspaceRoot, workspaceID, sourceConversationID, destinationContent string) error {
	sourceContent := filepath.Join(workspaceRoot, sessionBase(workspaceID, sourceConversationID))
	if filepath.Clean(sourceContent) == filepath.Clean(destinationContent) {
		return nil
	}
	budget := &forkCopyBudget{}
	for _, scope := range []string{"inputs", "artifacts"} {
		if err := copySessionScopeFiles(ctx, filepath.Join(sourceContent, scope), filepath.Join(destinationContent, scope), budget); err != nil {
			return err
		}
	}
	return nil
}

func copySessionScopeFiles(ctx context.Context, srcScopeDir, dstScopeDir string, budget *forkCopyBudget) error {
	srcRoot, err := os.OpenRoot(srcScopeDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = srcRoot.Close() }()
	safeSrc, err := safefs.OpenRoot(srcRoot)
	if err != nil {
		return err
	}
	defer func() { _ = safeSrc.Close() }()
	dstRoot, err := os.OpenRoot(dstScopeDir)
	if err != nil {
		return err
	}
	defer func() { _ = dstRoot.Close() }()

	return fs.WalkDir(safeSrc.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		return copySessionScopeEntry(ctx, safeSrc, dstRoot, name, entry, budget)
	})
}

func skipForkEntry(name string, entry fs.DirEntry) (bool, error) {
	if name == "." || entry.Type()&os.ModeSymlink != 0 {
		return true, nil
	}
	if internalEditPath(name) || !safefs.ValidPath(name) || path.Base(name) == ".git" {
		return true, skipWorkspaceEntry(entry)
	}
	return false, nil
}

func copySessionScopeEntry(ctx context.Context, safeSrc *safefs.Root, dstRoot *os.Root, name string, entry fs.DirEntry, budget *forkCopyBudget) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if skip, err := skipForkEntry(name, entry); skip {
		return err
	}
	if budget.entries >= maxForkCopyEntries {
		return fs.SkipAll
	}
	info, err := safeSrc.Lstat(name)
	if err != nil {
		return err
	}
	budget.entries++
	if info.IsDir() {
		return dstRoot.MkdirAll(name, 0o750)
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	return copySessionScopeFile(ctx, safeSrc, dstRoot, name, info, budget)
}

func copySessionScopeFile(ctx context.Context, safeSrc *safefs.Root, dstRoot *os.Root, name string, info fs.FileInfo, budget *forkCopyBudget) error {
	dstFile, ok, err := createForkDestinationFile(dstRoot, name, info, budget)
	if err != nil || !ok {
		return err
	}
	srcFile, err := safeSrc.Open(name)
	if err != nil {
		_ = dstFile.Close()
		_ = dstRoot.Remove(name)
		return err
	}
	defer func() { _ = srcFile.Close() }()
	written, copyErr := io.Copy(dstFile, io.LimitReader(&contextFileReader{ctx: ctx, reader: srcFile}, info.Size()+1))
	closeErr := dstFile.Close()
	if copyErr != nil || closeErr != nil || written != info.Size() {
		_ = dstRoot.Remove(name)
		if copyErr != nil || closeErr != nil {
			return errors.Join(copyErr, closeErr)
		}
		return errors.New("forked file size changed during copy")
	}
	return nil
}

func createForkDestinationFile(dstRoot *os.Root, name string, info fs.FileInfo, budget *forkCopyBudget) (*os.File, bool, error) {
	if _, err := dstRoot.Lstat(name); err == nil {
		return nil, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	if info.Size() > maxForkCopyBytes-budget.bytes {
		return nil, false, errors.New("fork session file budget exceeded")
	}
	if parent := path.Dir(name); parent != "." && parent != "" {
		if err := dstRoot.MkdirAll(parent, 0o750); err != nil {
			return nil, false, err
		}
	}
	dstFile, err := dstRoot.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600|(info.Mode().Perm()&0o100))
	if errors.Is(err, fs.ErrExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	budget.bytes += info.Size()
	return dstFile, true, nil
}

type contextFileReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextFileReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
