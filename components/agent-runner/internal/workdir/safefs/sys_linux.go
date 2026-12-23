package safefs

import (
	"errors"
	"io/fs"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

func renameNoReplace(from int, source string, to int, destination string) error {
	return unix.Renameat2(from, source, to, destination, unix.RENAME_NOREPLACE)
}

func renameNoReplaceUnsupported(err error) bool {
	return errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS)
}

func isLinkNoReplaceFallbackFS(fsType int64) bool {
	return fsType == unix.NFS_SUPER_MAGIC || fsType == unix.V9FS_MAGIC
}

func supportsLinkNoReplaceFallback(parent int) bool {
	var info unix.Statfs_t
	if unix.Fstatfs(parent, &info) != nil {
		return false
	}
	return isLinkNoReplaceFallbackFS(int64(info.Type))
}

// HasEphemeralInodes 报告目标目录是否位于每次容器重启后重新分配 inode 的虚拟文件系统（如 gVisor 9p）上。
func HasEphemeralInodes(directory string) bool {
	var info unix.Statfs_t
	if unix.Statfs(directory, &info) != nil {
		return false
	}
	return int64(info.Type) == unix.V9FS_MAGIC
}

func publishFileNoReplace(parent int, source, destination string, original fs.FileInfo) error {
	err := renameNoReplace(parent, source, parent, destination)
	if !renameNoReplaceUnsupported(err) || !supportsLinkNoReplaceFallback(parent) {
		return err
	}
	return linkFileNoReplace(parent, source, destination, original)
}

func linkFileNoReplace(parent int, source, destination string, original fs.FileInfo) error {
	fd, err := unix.Openat(parent, source, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), source)
	defer func() { _ = file.Close() }()

	current, err := file.Stat()
	if err != nil {
		return err
	}
	if !current.Mode().IsRegular() || !os.SameFile(original, current) {
		return ErrPublicationSourceChanged
	}
	// NFS 拒绝 RENAME_NOREPLACE。通过进程自己的 FD 链接同一 inode，
	// 即使临时文件名被替换，目标仍不能指向替换对象或覆盖其他文件。
	return unix.Linkat(unix.AT_FDCWD, "/proc/self/fd/"+strconv.Itoa(fd), parent, destination, unix.AT_SYMLINK_FOLLOW)
}

func trustedRootPath(name string) string { return name }
