package sandboxsubscription

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const nativeTerminalPath = "PATH=/opt/java/jdk-21/bin:/opt/maven/bin:/opt/gradle/bin:/usr/local/cargo/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
const nativeDirectoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

var (
	errNativeProfile = errors.New("native terminal profile unavailable")
	// ErrInvalidCallback indicates a pasted OAuth callback URL is malformed or
	// does not match the active authorization attempt.
	ErrInvalidCallback = errors.New("invalid subscription callback")
)

func prepareNativeProfile(root string) (string, string, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" {
		return "", "", errNativeProfile
	}
	parentDir := filepath.Dir(root)
	if err := os.MkdirAll(parentDir, 0700); err != nil {
		return "", "", errNativeProfile
	}
	parent, err := unix.Open(parentDir, nativeDirectoryFlags, 0)
	if err != nil {
		return "", "", errNativeProfile
	}
	defer func() { _ = unix.Close(parent) }()
	profile, err := openNativeProfileDirectory(parent, filepath.Base(root))
	if err != nil {
		return "", "", err
	}
	defer func() { _ = unix.Close(profile) }()
	for _, name := range []string{"home", "config"} {
		dir, err := openNativeProfileDirectory(profile, name)
		if err != nil {
			return "", "", errNativeProfile
		}
		_ = unix.Close(dir)
	}
	return filepath.Join(root, "home"), filepath.Join(root, "config"), nil
}

func prepareNamedProfileDirectory(root, child string) (string, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" {
		return "", errNativeProfile
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		return "", errNativeProfile
	}
	parent, err := unix.Open(filepath.Dir(root), nativeDirectoryFlags, 0)
	if err != nil {
		return "", errNativeProfile
	}
	defer func() { _ = unix.Close(parent) }()
	baseFD, err := openNativeProfileDirectory(parent, filepath.Base(root))
	if err != nil {
		return "", err
	}
	defer func() { _ = unix.Close(baseFD) }()
	childFD, err := openNativeProfileDirectory(baseFD, child)
	if err != nil {
		return "", errNativeProfile
	}
	_ = unix.Close(childFD)
	return filepath.Join(root, child), nil
}

func openNativeProfileDirectory(parent int, name string) (int, error) {
	if err := unix.Mkdirat(parent, name, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, errNativeProfile
	}
	fd, err := unix.Openat(parent, name, nativeDirectoryFlags, 0)
	if err != nil {
		return -1, errNativeProfile
	}
	if err := restoreNativeProfileMode(fd); err != nil {
		_ = unix.Close(fd)
		return -1, errNativeProfile
	}
	return fd, nil
}

func restoreNativeProfileMode(fd int) error {
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || int64(info.Uid) != int64(os.Geteuid()) {
		return errNativeProfile
	}
	const mountedMode = unix.S_ISGID | 0770
	mode := info.Mode & 07777
	if mode&0077 == 0 {
		return nil
	}
	// Kubernetes fsGroup can reapply group access and setgid after mounting the Home volume.
	if mode != mountedMode || int64(info.Gid) != int64(os.Getegid()) {
		return errNativeProfile
	}
	return unix.Fchmod(fd, 0700)
}
