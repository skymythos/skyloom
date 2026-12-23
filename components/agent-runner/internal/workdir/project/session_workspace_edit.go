package project

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

type sessionFileEditRequest = workspaceedit.FileEditRequest

func randomEditSuffix() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(value[:])
}

func contentRevision(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}
func directoryRevision(info fs.FileInfo) string {
	return contentRevision([]byte(fmt.Sprintf("dir:%d:%d", info.ModTime().UnixNano(), info.Size())))
}

func editablePath(root *os.Root, name string) bool {
	if !validSessionFilePath(name) || !safefs.ValidPath(name) {
		return false
	}
	safe, err := safefs.OpenRoot(root)
	if err != nil {
		return false
	}
	defer func() { _ = safe.Close() }()
	_, err = safe.Lstat(name)
	return err == nil || errors.Is(err, fs.ErrNotExist)
}

func editRevision(root editFileSystem, name string) (string, fs.FileInfo, error) {
	file, err := root.Open(name)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return "", nil, err
	}
	if info.IsDir() {
		return directoryRevision(info), info, nil
	}
	if !info.Mode().IsRegular() || info.Size() > maxSessionFileUpload {
		return "", nil, fs.ErrInvalid
	}
	hash := sha256.New()
	read, err := io.Copy(hash, io.LimitReader(file, maxSessionFileUpload+1))
	after, statErr := file.Stat()
	if err != nil || statErr != nil {
		return "", nil, fs.ErrInvalid
	}
	if !stableEditRead(info, after, read) {
		return "", nil, fs.ErrInvalid
	}
	return hex.EncodeToString(hash.Sum(nil)), info, nil
}

func stableEditRead(before, after fs.FileInfo, read int64) bool {
	return read == before.Size() && read <= maxSessionFileUpload && before.ModTime().Equal(after.ModTime()) && before.Size() == after.Size()
}
