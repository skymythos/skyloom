package safefs

import (
	"io/fs"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func renameNoReplace(from int, source string, to int, destination string) error {
	return unix.RenameatxNp(from, source, to, destination, unix.RENAME_EXCL)
}

func publishFileNoReplace(parent int, source, destination string, _ fs.FileInfo) error {
	return renameNoReplace(parent, source, parent, destination)
}

// HasEphemeralInodes 报告目标目录是否位于每次容器重启后重新分配 inode 的虚拟文件系统上。
func HasEphemeralInodes(string) bool { return false }

// Darwin 仅规范操作系统拥有的 /var 和 /tmp 别名；用户目录中的 symlink 一律拒绝。
func trustedRootPath(name string) string {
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
