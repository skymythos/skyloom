package project

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// 镜像只提供扩展种子；复制完成后才发布目录，重启复用用户扩展。
func prepareProjectIDEExtensions(base *os.Root, seed string) (string, error) {
	target := filepath.Join(base.Name(), "extensions")
	if info, err := base.Lstat("extensions"); err == nil {
		if !info.IsDir() {
			return "", errors.New("project IDE extensions must be a directory")
		}
		return target, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	source, err := os.OpenRoot(seed)
	if err != nil {
		return "", err
	}
	defer func() { _ = source.Close() }()
	id, err := randomProjectIDEClientID()
	if err != nil {
		return "", err
	}
	temporary := ".extensions-" + id
	if err := base.Mkdir(temporary, 0o750); err != nil {
		return "", err
	}
	defer func() { _ = base.RemoveAll(temporary) }()
	if err := copyProjectIDEExtensions(base, source, temporary); err != nil {
		return "", fmt.Errorf("copy project IDE extensions: %w", err)
	}
	if err := base.Rename(temporary, "extensions"); err != nil {
		return "", err
	}
	return target, nil
}

func copyProjectIDEExtensions(destination, source *os.Root, temporary string) error {
	return fs.WalkDir(source.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(temporary, name)
		if entry.IsDir() {
			return destination.MkdirAll(target, 0o750)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unsupported bundled extension file: %s", name)
		}
		return copyProjectIDEExtensionFile(destination, source, target, name)
	})
}

func copyProjectIDEExtensionFile(destination, source *os.Root, target, name string) error {
	input, err := source.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	output, err := destination.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644|info.Mode()&0o111)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	return errors.Join(copyErr, output.Close())
}
