package sandboxidentity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const maxAuthorityFileBytes = 1 << 20

type authorityFile struct {
	CertificatePEM string `json:"certificatePEM"`
	PrivateKeyPEM  string `json:"privateKeyPEM"`
}

// LoadOrCreateAuthority 读取或创建单个 0600 JSON 文件，包含完整 CA 证书与私钥。
// path 不存在时创建父目录（0700）、生成 CA，写入同目录独占临时文件并同步，
// 再用原子且不覆盖的硬链接发布；并发竞争者读取胜出文件，始终返回同一个根。
// 例如首次调用 → 持久化新根，后续调用 → 载入原根；损坏或权限不安全时返回错误，
// 不重建或覆盖已有文件。此文件仅供控制面保存，禁止注入 Sandbox。
func LoadOrCreateAuthority(path string, now time.Time, lifetime time.Duration) (*Authority, error) {
	if path == "" {
		return nil, errors.New("authority path is required")
	}
	path = filepath.Clean(path)
	authority, err := loadAuthorityFile(path)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return authority, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create authority directory: %w", err)
	}
	authority, err = NewAuthority(now, lifetime)
	if err != nil {
		return nil, err
	}
	cert, key := authority.PEM()
	data, err := json.Marshal(authorityFile{CertificatePEM: string(cert), PrivateKeyPEM: string(key)})
	if err != nil {
		return nil, fmt.Errorf("encode authority file: %w", err)
	}
	if err := publishAuthorityFile(path, data); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return loadAuthorityFile(path)
}

func loadAuthorityFile(path string) (*Authority, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("stat authority file: %w", err)
	}
	if !before.Mode().IsRegular() || before.Mode().Perm() != 0o600 {
		return nil, errors.New("authority file must be a regular file with mode 0600")
	}
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("open authority file: %w", err)
	}
	info, statErr := file.Stat()
	var authority *Authority
	if statErr == nil && os.SameFile(before, info) && info.Mode().Perm() == 0o600 {
		authority, err = decodeAuthorityFile(file)
	} else {
		err = errors.New("authority file changed while opening")
	}
	if closeErr := file.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("close authority file: %w", closeErr)
	}
	return authority, err
}

func decodeAuthorityFile(reader io.Reader) (*Authority, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxAuthorityFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read authority file: %w", err)
	}
	if len(data) > maxAuthorityFileBytes {
		return nil, errors.New("authority file exceeds size limit")
	}
	var payload authorityFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("decode authority file: %w", err)
	}
	return ParseAuthority([]byte(payload.CertificatePEM), []byte(payload.PrivateKeyPEM))
}

func publishAuthorityFile(path string, data []byte) (err error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".sandbox-ca-*")
	if err != nil {
		return fmt.Errorf("create temporary authority file: %w", err)
	}
	defer func() {
		if removeErr := os.Remove(file.Name()); err == nil && removeErr != nil {
			err = fmt.Errorf("remove temporary authority file: %w", removeErr)
		}
	}()
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write authority file: %w", err)
	}
	if err := os.Link(file.Name(), path); err != nil {
		return fmt.Errorf("publish authority file: %w", err)
	}
	return syncAuthorityDirectory(filepath.Dir(path))
}

func syncAuthorityDirectory(path string) error {
	directory, err := os.Open(filepath.Clean(path))
	if err != nil {
		return fmt.Errorf("open authority directory: %w", err)
	}
	err = directory.Sync()
	if closeErr := directory.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("sync authority directory: %w", err)
	}
	return nil
}
