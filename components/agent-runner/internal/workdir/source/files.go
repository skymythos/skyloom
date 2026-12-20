package source

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const maxSourceBytes = 64 << 10

func digest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

func readDocument(name string, value any) ([]byte, error) {
	file, err := os.OpenFile(filepath.Clean(name), os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, maxSourceBytes+1))
	if err != nil || len(raw) > maxSourceBytes {
		return nil, errors.Join(err, errors.New("source document exceeds limit"))
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(value); err != nil {
		return nil, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("source document contains trailing data")
	}
	return raw, nil
}

// writeDocument 完整同步后才发布本地marker，失败保留消费事实，不重置首次资格。
func writeDocument(directory, name string, value any) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := root.OpenFile(name+".pending", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(raw)
	if err = errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err = root.Rename(name+".pending", name); err != nil {
		return err
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func writeExclusiveDocument(name string, value any) error {
	directory, err := os.OpenRoot(filepath.Dir(name))
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	file, err := directory.OpenFile(filepath.Base(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return errors.Join(err, file.Close())
	}
	_, writeErr := file.Write(raw)
	if err = errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	dir, err := directory.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
