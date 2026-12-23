package runtimefeature

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// download 保留取消/断网前的部分内容；续传必须匹配 Content-Range，最后校验固定 SHA256。
func (d *BrowserDriver) download(ctx context.Context, path string, progress func(int64, int64)) error {
	offset, err := d.resumeOffset(path)
	if err != nil {
		return err
	}
	if offset > 0 && archiveMatches(path, d.manifest.SHA256) {
		progress(offset, offset)
		return nil
	}
	response, err := d.downloadResponse(ctx, offset)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }() // 已校验读取内容；读连接关闭失败不改变安装事实。
	offset, total, err := downloadRange(response, offset)
	if err != nil {
		return err
	}
	if total == 0 {
		total = d.manifest.Size
	}
	if d.manifest.Size > 0 && total != d.manifest.Size {
		return errors.New("browser archive size changed")
	}
	return d.receiveArchive(ctx, path, response.Body, offset, total, progress)
}

// 完整但损坏的残留不能再发越界 Range；清空后允许下一次显式启用重新下载。
func (d *BrowserDriver) resumeOffset(path string) (int64, error) {
	size, err := partialSize(path)
	if err != nil || d.manifest.Size <= 0 || size < d.manifest.Size || archiveMatches(path, d.manifest.SHA256) {
		return size, err
	}
	return 0, os.Remove(path)
}

func (d *BrowserDriver) downloadResponse(ctx context.Context, offset int64) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, d.manifest.URL, nil)
	if err != nil {
		return nil, err
	}
	if offset > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	return d.client.Do(request)
}

func (d *BrowserDriver) receiveArchive(ctx context.Context, path string, source io.Reader, offset, total int64, progress func(int64, int64)) error {
	file, err := openPartial(path, offset)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }() // 提前失败时回收；成功路径在校验前检查写关闭结果。
	digest, err := archivePrefixHash(path, offset)
	if err != nil {
		return err
	}
	progress(offset, total)
	observer := &downloadProgress{notify: progress, total: total, downloaded: offset, reported: offset}
	written, copyErr := io.Copy(io.MultiWriter(file, digest, observer), io.LimitReader(source, maxBrowserArchiveBytes-offset+1))
	if err := errors.Join(copyErr, file.Close(), ctx.Err()); err != nil {
		return err
	}
	if total > 0 && written+offset < total {
		return errors.New("incomplete browser download")
	}
	if written+offset > maxBrowserArchiveBytes || hex.EncodeToString(digest.Sum(nil)) != d.manifest.SHA256 {
		return errors.Join(errors.New("browser checksum mismatch"), os.Remove(path))
	}
	progress(written+offset, total)
	return nil
}

func openPartial(path string, offset int64) (*os.File, error) {
	file, err := openScopedFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if offset == 0 {
		if err := file.Truncate(0); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// openScopedFile 用目录句柄限制文件访问；文件名不会变成进程工作目录之外的隐式相对路径。
func openScopedFile(path string, flags int, mode os.FileMode) (*os.File, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.OpenFile(filepath.Base(path), flags, mode)
}

func downloadRange(response *http.Response, offset int64) (int64, int64, error) {
	if response.StatusCode == http.StatusOK {
		if response.ContentLength > maxBrowserArchiveBytes {
			return 0, 0, errors.New("browser download exceeds budget")
		}
		return 0, max(response.ContentLength, 0), nil
	}
	var start, end, total int64
	count, err := fmt.Sscanf(response.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total)
	if response.StatusCode != http.StatusPartialContent || err != nil || count != 3 || start != offset || end < start || total <= end || total > maxBrowserArchiveBytes {
		return 0, 0, errors.New("browser range response rejected")
	}
	return offset, total, nil
}

func partialSize(path string) (int64, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBrowserArchiveBytes {
		return 0, errors.New("invalid browser partial download")
	}
	return info.Size(), nil
}

func archivePrefixHash(path string, size int64) (hash.Hash, error) {
	digest := sha256.New()
	if size == 0 {
		return digest, nil
	}
	file, err := openScopedFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	_, err = io.CopyN(digest, file, size)
	return digest, err
}

func archiveMatches(path, expected string) bool {
	file, err := openScopedFile(path, os.O_RDONLY, 0)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	digest := sha256.New()
	_, err = io.Copy(digest, file)
	return err == nil && hex.EncodeToString(digest.Sum(nil)) == expected
}

type downloadProgress struct {
	notify                      func(int64, int64)
	downloaded, total, reported int64
}

func (p *downloadProgress) Write(value []byte) (int, error) {
	p.downloaded += int64(len(value))
	if p.downloaded-p.reported >= 1<<20 {
		p.notify(p.downloaded, p.total)
		p.reported = p.downloaded
	}
	return len(value), nil
}
