package safefs

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ErrPublicationSourceChanged 表示临时名已不再指向准备阶段的原文件。
var ErrPublicationSourceChanged = errors.New("temporary file identity changed")

func (r *Root) Mkdir(name string, mode fs.FileMode) error {
	if r.readOnly {
		return fs.ErrPermission
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	parent, err := r.parent(name)
	if err != nil {
		return err
	}
	return unix.Mkdirat(int(parent.Fd()), path.Base(name), uint32(mode.Perm()))
}

// Remove 删除固定父目录中的叶子；目录仅允许非递归删除。
func (r *Root) Remove(name string) error {
	if r.readOnly {
		return fs.ErrPermission
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	parent, err := r.parent(name)
	if err != nil {
		return err
	}
	var info unix.Stat_t
	if err = unix.Fstatat(int(parent.Fd()), path.Base(name), &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if info.Mode&unix.S_IFMT == unix.S_IFLNK {
		return fs.ErrInvalid
	}
	flags := 0
	if info.Mode&unix.S_IFMT == unix.S_IFDIR {
		flags = unix.AT_REMOVEDIR
	}
	return unix.Unlinkat(int(parent.Fd()), path.Base(name), flags)
}
func (r *Root) Rename(source, destination string) error { return r.rename(source, destination, false) }

// RenameNoReplace 使用内核不覆盖语义，目标存在时失败。
func (r *Root) RenameNoReplace(source, destination string) error {
	return r.rename(source, destination, true)
}

// PublishFileNoReplace 将同一目录下的临时文件发布到空闲文件名。
// 文件系统不支持无覆盖重命名时可能保留临时名，调用方负责清理。
func (r *Root) PublishFileNoReplace(source, destination string, original fs.FileInfo) error {
	if r.readOnly {
		return fs.ErrPermission
	}
	if original == nil || !original.Mode().IsRegular() || !ValidPath(destination) || destination == "." || path.Dir(source) != path.Dir(destination) {
		return fs.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	parent, err := r.parent(source)
	if err != nil {
		return err
	}
	return publishFileNoReplace(int(parent.Fd()), path.Base(source), path.Base(destination), original)
}

func (r *Root) rename(source, destination string, noReplace bool) error {
	if r.readOnly {
		return fs.ErrPermission
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	from, err := r.parent(source)
	if err != nil {
		return err
	}
	to, err := r.parent(destination)
	if err != nil {
		return err
	}
	if noReplace {
		return renameNoReplace(int(from.Fd()), path.Base(source), int(to.Fd()), path.Base(destination))
	}
	return unix.Renameat(int(from.Fd()), path.Base(source), int(to.Fd()), path.Base(destination))
}

// ScopeRoot 先用 nofollow 固定目标，再核对 os.Root 的对象身份并保留真实 Name 供隔离子进程使用。
// 并发 alias 指向 .fusion 或根外对象时身份不匹配，关闭候选句柄且不读取目标内容。
func ScopeRoot(root *os.Root, name string) (*os.Root, error) {
	boundary, err := OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = boundary.Close() }()
	file, err := boundary.OpenFile(name, os.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	expected, err := file.Stat()
	if err != nil {
		return nil, err
	}
	candidate, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	actual, err := candidate.Stat(".")
	if err != nil || !os.SameFile(expected, actual) {
		return nil, errors.Join(fs.ErrInvalid, err, candidate.Close())
	}
	return candidate, nil
}

// MkdirAll 从系统根逐级固定父FD后创建业务目录；绝不先沿可变路径触盘再验证。
func MkdirAll(name string, mode fs.FileMode) error {
	if !filepath.IsAbs(name) {
		return fs.ErrInvalid
	}
	name = trustedRootPath(filepath.Clean(name))
	relative := strings.TrimPrefix(name, "/")
	root, err := Open("/")
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if relative == "" {
		return nil
	}
	return root.MkdirAll(relative, mode)
}

// MkdirAll 固定每一级已存在或新建目录，拒绝路径中的.git/.fusion和symlink。
func (r *Root) MkdirAll(name string, mode fs.FileMode) error {
	if r.readOnly {
		return fs.ErrPermission
	}
	if !validPath(name, r.allowGit) {
		return fs.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == "." {
		return nil
	}
	current := ""
	for part := range strings.SplitSeq(name, "/") {
		parent, err := r.directory(path.Dir(path.Join(current, part)))
		if err != nil {
			return err
		}
		err = unix.Mkdirat(int(parent.Fd()), part, uint32(mode.Perm()))
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		current = path.Join(current, part)
		if _, err = r.directory(current); err != nil {
			return err
		}
	}
	return nil
}
