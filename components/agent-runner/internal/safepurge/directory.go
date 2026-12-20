// Package safepurge 固定可信根以下的目录句柄，拒绝并发符号链接或对象替换。
package safepurge

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// OpenDirectory 逐级固定目录，校验打开前、已打开对象和打开后身份一致；调用者关闭返回句柄。
func OpenDirectory(base *os.Root, relative string) (*os.Root, error) {
	return openDirectory(base, relative, nil)
}
func openDirectory(base *os.Root, relative string, afterInspect func(string)) (*os.Root, error) {
	if filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, fs.ErrInvalid
	}
	current, err := base.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	for part := range strings.SplitSeq(filepath.Clean(relative), string(filepath.Separator)) {
		if part == "." {
			continue
		}
		next, e := openChild(current, part, afterInspect)
		closeErr := current.Close()
		if e != nil {
			return nil, e
		}
		if closeErr != nil {
			_ = next.Close()
			return nil, closeErr
		}
		current = next
	}
	return current, nil
}
func openChild(parent *os.Root, name string, afterInspect func(string)) (*os.Root, error) {
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, fs.ErrInvalid
	}
	if afterInspect != nil {
		afterInspect(name)
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if err = validateOpenedDirectory(parent, child, name, before); err != nil {
		return nil, errors.Join(err, child.Close())
	}
	return child, nil
}

func validateOpenedDirectory(parent, child *os.Root, name string, before os.FileInfo) error {
	pinned, pinErr := child.Stat(".")
	after, statErr := parent.Lstat(name)
	if pinErr != nil || statErr != nil {
		return errors.Join(pinErr, statErr)
	}
	if after.Mode()&os.ModeSymlink != 0 || !os.SameFile(before, pinned) || !os.SameFile(before, after) {
		return fs.ErrInvalid
	}
	return nil
}

// Sync 将目录项变更落盘，使用固定句柄而不重新解析绝对路径。
func Sync(root *os.Root) error {
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

// RemoveDirectory 固定待删除目录本身后清除内容；最终仅对父目录执行非递归Remove。
// accept 可核对持久对象身份。名字被换成其他非空目录时绝不递归清理替换对象。
func RemoveDirectory(parent *os.Root, name string, accept func(os.FileInfo) bool) error {
	root, pinned, err := openAcceptedDirectory(parent, name, accept)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err = clearDirectory(root); err != nil {
		return err
	}
	current, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(pinned, current) {
		return fs.ErrInvalid
	}
	if err = parent.Remove(name); err != nil {
		return err
	}
	return Sync(parent)
}
func clearDirectory(root *os.Root) error {
	file, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, readErr := file.ReadDir(-1)
	if err = errors.Join(readErr, file.Close()); err != nil {
		return err
	}
	for _, entry := range entries {
		if err = root.RemoveAll(entry.Name()); err != nil {
			return err
		}
	}
	return Sync(root)
}

func openAcceptedDirectory(parent *os.Root, name string, accept func(os.FileInfo) bool) (*os.Root, os.FileInfo, error) {
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if accept != nil && !accept(before) {
		return nil, nil, fs.ErrInvalid
	}
	root, err := OpenDirectory(parent, name)
	if err != nil {
		return nil, nil, err
	}
	pinned, err := root.Stat(".")
	if err != nil {
		return nil, nil, errors.Join(err, root.Close())
	}
	if !os.SameFile(before, pinned) {
		return nil, nil, errors.Join(fs.ErrInvalid, root.Close())
	}
	return root, pinned, nil
}

// Open 从固定的文件系统根逐级无跟随打开绝对目录。Darwin只规范系统自带/var和/tmp别名。
func Open(path string) (*os.Root, error) {
	if !filepath.IsAbs(path) {
		return nil, fs.ErrInvalid
	}
	path = trustedSystemPath(filepath.Clean(path))
	root, err := os.OpenRoot(string(filepath.Separator))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return OpenDirectory(root, strings.TrimPrefix(path, string(filepath.Separator)))
}
func trustedSystemPath(path string) string {
	for _, prefix := range []string{"/var", "/tmp"} {
		if path != prefix && !strings.HasPrefix(path, prefix+"/") {
			continue
		}
		target, err := os.Readlink(prefix)
		if err == nil && (target == "private"+prefix || target == "/private"+prefix) {
			return "/private" + path
		}
	}
	return path
}

// ReadDir 从固定目录句柄读取条目，避免重新解析绝对目录名。
func ReadDir(root *os.Root) ([]os.DirEntry, error) {
	file, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	entries, readErr := file.ReadDir(-1)
	return entries, errors.Join(readErr, file.Close())
}
