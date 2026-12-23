// Package safefs 固定目录描述符，防止并发 symlink 替换把业务文件操作导向管理数据。
package safefs

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// Root 拥有根目录和已固定父目录。Pin 后的动作使用相同父FD；它不提供并发内容CAS。
type Root struct {
	mu       sync.Mutex
	file     *os.File
	parents  map[string]*os.File
	allowGit bool
	readOnly bool
}

// Open 打开可信绑定根。根以下所有路径必须逐级 nofollow。
func Open(name string) (*Root, error) { return openPath(name, false) }

// OpenReadOnlyMetadata 仅供可信Git读取器打开元数据；允许.git，仍拒绝.fusion和symlink，拒绝写入。
func OpenReadOnlyMetadata(name string) (*Root, error) { return openPath(name, true) }

func openPath(name string, metadata bool) (*Root, error) {
	if !filepath.IsAbs(name) {
		return nil, fs.ErrInvalid
	}
	name = trustedRootPath(filepath.Clean(name))
	relative := strings.TrimPrefix(name, "/")
	if relative != "" && !validPath(relative, metadata) {
		return nil, fs.ErrInvalid
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for part := range strings.SplitSeq(relative, "/") {
		if part == "" {
			continue
		}
		next, openErr := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		closeErr := unix.Close(fd)
		if openErr != nil {
			return nil, openErr
		}
		if closeErr != nil {
			_ = unix.Close(next)
			return nil, closeErr
		}
		fd = next
	}
	root := newRoot(os.NewFile(uintptr(fd), name))
	root.allowGit, root.readOnly = metadata, metadata
	return root, nil
}

// OpenRoot 从已打开的 os.Root 复制根FD。例如根内 alias -> .fusion 时 Open("alias/x") 拒绝。
func OpenRoot(root *os.Root) (*Root, error) {
	file, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	return newRoot(file), nil
}
func newRoot(file *os.File) *Root { return &Root{file: file, parents: make(map[string]*os.File)} }

// OpenRoot 从当前根内以 nofollow 固定子目录；子根继承只读和 Git 元数据权限。
func (r *Root) OpenRoot(name string) (*Root, error) {
	file, err := r.OpenFile(name, os.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	child := newRoot(file)
	child.readOnly, child.allowGit = r.readOnly, r.allowGit
	return child, nil
}

// ValidPath 只允许根内业务路径，拒绝管理目录、反斜线和非规范路径。
func ValidPath(name string) bool { return validPath(name, false) }
func validPath(name string, allowGit bool) bool {
	if name == "." {
		return true
	}
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".fusion" || part == ".git" && !allowGit {
			return false
		}
	}
	return true
}

// Close 释放本实例持有的全部FD。
func (r *Root) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var err error
	for _, file := range r.parents {
		err = errors.Join(err, file.Close())
	}
	r.parents = nil
	return errors.Join(err, r.file.Close())
}

func (r *Root) directory(name string) (*os.File, error) {
	if !validPath(name, r.allowGit) {
		return nil, fs.ErrInvalid
	}
	if name == "." {
		return r.file, nil
	}
	if file := r.parents[name]; file != nil {
		return file, nil
	}
	parent, err := r.directory(path.Dir(name))
	if err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(parent.Fd()), path.Base(name), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	r.parents[name] = file
	return file, nil
}
func (r *Root) parent(name string) (*os.File, error) {
	if name == "." || !validPath(name, r.allowGit) {
		return nil, fs.ErrInvalid
	}
	return r.directory(path.Dir(name))
}

// Pin 在检查内容前固定所有父目录；后续 rename/unlink 绝不重新解析父路径。
func (r *Root) Pin(names ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, err := r.parent(name); err != nil {
			return err
		}
	}
	return nil
}

// Open 逐级固定目录并以 O_NOFOLLOW 打开叶子。输入符号链接返回错误，绝不跟随。
func (r *Root) Open(name string) (*os.File, error) { return r.OpenFile(name, os.O_RDONLY, 0) }
func (r *Root) OpenFile(name string, flag int, mode fs.FileMode) (*os.File, error) {
	if r.readOnly && flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
		return nil, fs.ErrPermission
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == "." {
		fd, err := unix.Openat(int(r.file.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), name), nil
	}
	parent, err := r.parent(name)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(parent.Fd()), path.Base(name), flag|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, uint32(mode.Perm()))
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}
func (r *Root) Lstat(name string) (fs.FileInfo, error) {
	file, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return file.Stat()
}
func (r *Root) Stat(name string) (fs.FileInfo, error) { return r.Lstat(name) }
func (r *Root) ReadFile(name string) ([]byte, error)  { return fs.ReadFile(rootFS{r}, name) }
func (r *Root) ReadDir(name string) ([]fs.DirEntry, error) {
	file, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return file.ReadDir(-1)
}
func (r *Root) FS() fs.FS { return rootFS{r} }

type rootFS struct{ root *Root }

func (f rootFS) Open(name string) (fs.File, error) { return f.root.Open(name) }
