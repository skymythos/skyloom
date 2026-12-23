package lifecycle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// DefaultCredentialDir 是运行时接收恢复凭据的默认私密目录。
var DefaultCredentialDir = filepath.Join("/var/run/fusion-agent", "credentials")

var validCredentialKeyPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// ValidateCredentialKey 校验凭据键名是否符合环境变量标识符规范，阻止路径穿越。
func ValidateCredentialKey(key string) error {
	if !validCredentialKeyPattern.MatchString(key) {
		return fmt.Errorf("invalid credential key %q", key)
	}
	return nil
}

// WriteCredentials 校验全部键名后，将非空凭据以 0700 目录与 0600 临时文件原子重命名写入目标目录。
func WriteCredentials(dir string, credentials map[string]string) error {
	if dir == "" {
		dir = DefaultCredentialDir
	}
	keys := make([]string, 0, len(credentials))
	for key, value := range credentials {
		if err := ValidateCredentialKey(key); err != nil {
			return err
		}
		if value != "" {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	if err := ensureCredentialDir(dir); err != nil {
		return err
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := writeCredentialFile(dir, key, credentials[key]); err != nil {
			return err
		}
	}
	return nil
}

func ensureCredentialDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("credential directory must be a real directory")
	}
	return nil
}

func writeCredentialFile(dir, key, value string) error {
	tempFile, err := os.CreateTemp(dir, "."+key+".tmp-*")
	if err != nil {
		return err
	}
	tempPath := tempFile.Name()
	keepTemp := false
	defer func() {
		if !keepTemp {
			_ = os.Remove(tempPath)
		}
	}()
	if err := tempFile.Chmod(0o600); err != nil {
		_ = tempFile.Close()
		return err
	}
	if _, err := tempFile.WriteString(value); err != nil {
		_ = tempFile.Close()
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	target := filepath.Join(dir, key)
	if err := os.Rename(tempPath, target); err != nil {
		return err
	}
	keepTemp = true
	return nil
}
