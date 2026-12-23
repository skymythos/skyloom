package runtimefeature

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"sync"
	"syscall"
	"time"
)

// ErrBrowserInUse 表示其他浏览器会话正在使用安装缓存，不能卸载或替换。
var ErrBrowserInUse = errors.New("browser installation is in use")

func (d *BrowserDriver) cacheLock(ctx context.Context, exclusive, wait bool) (*os.File, error) {
	if err := os.MkdirAll(d.root, 0o700); err != nil {
		return nil, err
	}
	file, err := d.openCacheLock("cache.lock")
	if err != nil {
		return nil, err
	}
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	for {
		err = syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = file.Close()
			return nil, err
		}
		if !wait {
			_ = file.Close()
			return nil, ErrBrowserInUse
		}
		if err := waitForCache(ctx); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
}

// CheckUnused 查询缓存能否卸载；真正卸载时仍再次持独占锁，避免查询与动作间的竞争。
func (d *BrowserDriver) CheckUnused() error {
	file, err := d.previewLock(true)
	if err != nil {
		return err
	}
	return file.Close()
}

// AcquireInstallation 显式准备固定制品并持有共享使用租约；release 后才允许卸载缓存。
// 已安装时不下载、不启动自动化浏览器，也不修改其 state.json。
func (d *BrowserDriver) AcquireInstallation(ctx context.Context, progress func(int64, int64)) (string, func(), error) {
	preview, err := d.previewLock(false)
	if err != nil {
		return "", nil, err
	}
	success := false
	defer func() {
		if !success {
			_ = preview.Close()
		}
	}()
	file, err := d.installedLease(ctx, progress)
	if err != nil {
		return "", nil, err
	}
	var once sync.Once
	success = true
	return d.executable(), func() { once.Do(func() { _ = file.Close(); _ = preview.Close() }) }, nil
}

func (d *BrowserDriver) previewLock(exclusive bool) (*os.File, error) {
	if err := os.MkdirAll(d.root, 0o700); err != nil {
		return nil, err
	}
	file, err := d.openCacheLock("preview-use.lock")
	if err != nil {
		return nil, err
	}
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	if err = syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrBrowserInUse
		}
		return nil, err
	}
	return file, nil
}

// 锁文件须原子创建且拒绝符号链接；不能在并发首次开启时先查询存在性再创建。
func (d *BrowserDriver) openCacheLock(name string) (*os.File, error) {
	directory, err := os.Open(d.root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	flags := unix.O_RDWR | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Openat(int(directory.Fd()), name, flags|unix.O_CREAT|unix.O_EXCL, 0o600)
	if errors.Is(err, unix.EEXIST) {
		fd, err = unix.Openat(int(directory.Fd()), name, flags, 0o600)
	}
	if err != nil {
		return nil, fmt.Errorf("create browser cache lock %s: %w", name, err)
	}
	return os.NewFile(uintptr(fd), name), nil
}

// installedLease 在共享锁下检查安装事实；抢不到安装独占锁时回到共享检查，
// 让先完成安装并长持共享租约的另一浏览器不阻塞后续复用。
func (d *BrowserDriver) installedLease(ctx context.Context, progress func(int64, int64)) (*os.File, error) {
	for {
		shared, err := d.cacheLock(ctx, false, true)
		if err != nil {
			return nil, err
		}
		if d.Installed() {
			return shared, nil
		}
		_ = shared.Close()
		exclusive, err := d.cacheLock(ctx, true, false)
		if errors.Is(err, ErrBrowserInUse) {
			if err = waitForCache(ctx); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if err = d.prepareLease(ctx, exclusive, progress); err != nil {
			_ = exclusive.Close()
			return nil, fmt.Errorf("prepare browser installation lease: %w", err)
		}
		return exclusive, nil
	}
}
func waitForCache(ctx context.Context) error {
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (d *BrowserDriver) prepareLease(ctx context.Context, file *os.File, progress func(int64, int64)) error {
	if !d.Installed() {
		if err := d.install(ctx, progress); err != nil {
			return err
		}
	}
	return syscall.Flock(int(file.Fd()), syscall.LOCK_SH)
}
