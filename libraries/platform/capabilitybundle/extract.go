package skillbundle

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Extract validates the complete archive before creating destination or any
// child. Destination must either not exist or be an empty, real directory.
func (compiler *Compiler) Extract(archive []byte, destination string) (ValidationReport, error) {
	return compiler.extract(archive, destination, true)
}

// ExtractPackage 与 Extract 使用相同的安全规则，但不要求根目录有 SKILL.md。
// Worker 用它解压已按摘要校验的 CLI 包。
func (compiler *Compiler) ExtractPackage(archive []byte, destination string) (ValidationReport, error) {
	return compiler.extract(archive, destination, false)
}

func (compiler *Compiler) extract(archive []byte, destination string, requireSkill bool) (ValidationReport, error) {
	files, report := compiler.filesFromZIP(archive, requireSkill)
	digest := sha256.Sum256(archive)
	report.SHA256 = hex.EncodeToString(digest[:])
	if !report.Valid {
		return report, ErrInvalidBundle
	}
	created, err := prepareDestination(destination)
	if err != nil {
		return report, err
	}
	if err := writeEntries(destination, files); err != nil {
		if created {
			_ = os.RemoveAll(destination)
		}
		return report, err
	}
	return report, nil
}

// writeEntries 在 destination 下写入已校验的目录和普通文件。写入都限制在 destination 内。
func writeEntries(destination string, files []File) error {
	root, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, file := range files {
		if err := writeEntry(root, destination, file); err != nil {
			return err
		}
	}
	return nil
}

func writeEntry(root *os.Root, destination string, file File) error {
	relative := filepath.FromSlash(strings.TrimSuffix(file.Path, "/"))
	if file.Mode.IsDir() {
		if err := secureMkdirAll(destination, relative); err != nil {
			return err
		}
		return root.Chmod(relative, 0o755)
	}
	if parent := filepath.Dir(relative); parent != "." {
		if err := secureMkdirAll(destination, parent); err != nil {
			return err
		}
	}
	output, err := root.OpenFile(relative, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create bundle file %q: %w", file.Path, err)
	}
	_, writeErr := output.Write(file.Content)
	closeErr := output.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return fmt.Errorf("write bundle file %q: %w", file.Path, err)
	}
	if err := root.Chmod(relative, file.Mode.Perm()); err != nil {
		return fmt.Errorf("set bundle file mode %q: %w", file.Path, err)
	}
	return nil
}

func prepareDestination(destination string) (bool, error) {
	if strings.TrimSpace(destination) == "" {
		return false, errors.New("skill bundle destination is required")
	}
	info, err := os.Lstat(destination)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(destination, 0o755); err != nil {
			return false, fmt.Errorf("create skill bundle destination: %w", err)
		}
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect skill bundle destination: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("skill bundle destination must be a real directory")
	}
	entries, err := os.ReadDir(destination)
	if err != nil {
		return false, fmt.Errorf("read skill bundle destination: %w", err)
	}
	if len(entries) != 0 {
		return false, ErrDestinationNotEmpty
	}
	return false, nil
}

func secureMkdirAll(root, relative string) error {
	current := root
	for _, segment := range strings.Split(relative, string(filepath.Separator)) {
		if segment == "" || segment == "." {
			continue
		}
		current = filepath.Join(current, segment)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(current, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				return fmt.Errorf("create bundle directory %q: %w", relative, err)
			}
			info, err = os.Lstat(current)
		}
		if err != nil {
			return fmt.Errorf("inspect bundle directory %q: %w", relative, err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("bundle directory %q is not a real directory", relative)
		}
	}
	return nil
}
