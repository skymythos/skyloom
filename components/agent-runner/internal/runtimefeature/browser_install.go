package runtimefeature

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/safearchive"
)

const maxBrowserArchiveBytes int64 = 384 << 20
const maxBrowserExtractBytes int64 = 1 << 30

// Install 复用镜像预装制品或已有缓存；仅缺失时在临时目录下载、校验并原子发布。
// 中断或校验失败不产生 installed.json，已有用户工作目录不受影响。
func (d *BrowserDriver) Install(ctx context.Context, progress func(int64, int64)) error {
	lock, err := d.installedLease(ctx, progress)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	return nil
}

func (d *BrowserDriver) install(ctx context.Context, progress func(int64, int64)) (result error) {
	if err := os.MkdirAll(d.root, 0o700); err != nil {
		return err
	}
	if err := d.cleanTemporary(); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(d.root, ".install-")
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, os.RemoveAll(stage)) }()
	archive := filepath.Join(d.root, "download.zip.part")
	if err := d.download(ctx, archive, progress); err != nil {
		return err
	}
	destination := filepath.Join(stage, "cache")
	if err := extractBrowserArchive(ctx, archive, destination); err != nil {
		return err
	}
	return d.publishInstallation(destination, archive)
}

func (d *BrowserDriver) publishInstallation(destination, archive string) error {
	info, err := os.Stat(filepath.Join(destination, d.manifest.Directory, "chrome"))
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return errors.New("browser executable missing")
	}
	if err := os.RemoveAll(filepath.Join(d.root, "cache")); err != nil {
		return err
	}
	if err := os.Rename(destination, filepath.Join(d.root, "cache")); err != nil {
		return err
	}
	receipt, err := json.Marshal(map[string]string{"version": d.Version(), "sha256": d.manifest.SHA256})
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(d.root, "installed.json"), receipt); err != nil {
		return err
	}
	return os.Remove(archive)
}

func extractBrowserArchive(ctx context.Context, source, destination string) error {
	return safearchive.ExtractZipToDir(ctx, source, destination, safearchive.ZipLimits{
		MaxTotalBytes:  maxBrowserExtractBytes,
		RejectSymlinks: true,
		PreserveExec:   true,
	})
}
