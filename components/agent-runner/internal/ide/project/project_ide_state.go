package project

import (
	"errors"
	"os"
	"path/filepath"
)

func openProjectIDEState(base string) (*os.Root, error) {
	parent, err := os.OpenRoot(filepath.Dir(base))
	if err != nil {
		return nil, err
	}
	defer func() { _ = parent.Close() }()
	name := filepath.Base(base)
	if err := parent.Mkdir(name, 0o750); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, errors.New("project IDE state must be a directory, not a symbolic link")
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if !projectIDEStateUnchanged(parent, root, name, before) {
		_ = root.Close()
		return nil, errors.New("project IDE state directory changed")
	}
	return root, nil
}

func projectIDEStateUnchanged(parent, root *os.Root, name string, before os.FileInfo) bool {
	pinned, pinErr := root.Stat(".")
	after, statErr := parent.Lstat(name)
	return pinErr == nil && statErr == nil && os.SameFile(before, pinned) && os.SameFile(before, after)
}

func writeProjectIDEFile(root *os.Root, name string, content []byte, mode os.FileMode) error {
	id, err := randomProjectIDEClientID()
	if err != nil {
		return err
	}
	temporary := ".state-" + id
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(temporary) }()
	_, writeErr := file.Write(content)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return root.Rename(temporary, name)
}

func prepareProjectIDEUserState(root *os.Root) error {
	if err := root.MkdirAll("data/User", 0o750); err != nil {
		return err
	}
	return writeProjectIDESettings(root)
}
