package ide

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// prepareExtensions 将镜像内只读扩展当作种子，首次启动时原子发布到实例目录。
// 已发布的真实目录会直接复用，从而保留 code-server 元数据和用户安装的扩展。
func prepareExtensions(seedRoot, instanceRoot string) (string, error) {
	destination := filepath.Join(instanceRoot, "extensions")
	info, err := os.Lstat(destination)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("existing extensions path is not a directory")
		}
		return destination, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect extensions directory: %w", err)
	}
	if err = validateExtensionSeed(seedRoot); err != nil {
		return "", err
	}
	temporary, err := os.MkdirTemp(instanceRoot, ".extensions-seed-")
	if err != nil {
		return "", fmt.Errorf("create temporary extensions directory: %w", err)
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(temporary)
		}
	}()
	if err = os.CopyFS(temporary, os.DirFS(seedRoot)); err != nil {
		return "", fmt.Errorf("copy bundled extensions: %w", err)
	}
	if err = os.Rename(temporary, destination); err != nil {
		return "", fmt.Errorf("publish extensions directory: %w", err)
	}
	published = true
	return destination, nil
}

func validateExtensionSeed(root string) error {
	info, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("inspect bundled extensions: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("bundled extensions path is not a directory")
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("bundled extensions contain unsupported entry %q", path)
		}
		return nil
	})
}
