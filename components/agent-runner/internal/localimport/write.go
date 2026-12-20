package localimport

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func marshalManifest(m Manifest) ([]byte, error) {
	if len(m.Items) > maxItems || len(m.Warnings) > maxWarnings {
		return nil, fmt.Errorf("导入清单超过条目或警告上限")
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if len(data) > maxManifestBytes {
		return nil, fmt.Errorf("导入清单超过大小上限")
	}
	return data, nil
}

func writeZipManifest(f *os.File, data []byte) error {
	z := zip.NewWriter(f)
	w, err := z.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Store})
	if err == nil {
		_, err = w.Write(data)
	}
	if closeErr := z.Close(); err == nil {
		err = closeErr
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// Write 创建不覆盖已有文件的私有 ZIP；失败时删除未完成输出。
func Write(path string, m Manifest) (err error) {
	data, err := marshalManifest(m)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := root.Close(); err == nil {
			err = closeErr
		}
	}()
	base := filepath.Base(path)
	f, err := root.OpenFile(base, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = root.Remove(base)
		}
	}()
	err = writeZipManifest(f, data)
	return err
}

// WriteOverwrite 在同目录 os.OpenRoot 内以 0600 写临时文件并原子替换目标 ZIP。
func WriteOverwrite(path string, m Manifest) (err error) {
	data, err := marshalManifest(m)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := root.Close(); err == nil {
			err = closeErr
		}
	}()
	base := filepath.Base(path)
	tmpName, err := tempZipName(base)
	if err != nil {
		return err
	}
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = root.Remove(tmpName)
		}
	}()
	if err = writeZipManifest(f, data); err != nil {
		return err
	}
	err = root.Rename(tmpName, base)
	return err
}

func tempZipName(base string) (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return fmt.Sprintf(".%s.tmp-%s", base, hex.EncodeToString(buf)), nil
}
