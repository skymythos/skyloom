// Package capabilityregistry owns the trusted Local Registry boundary.  It
// deliberately keeps BlobStore small so PostgreSQL/S3 implementations can be
// added without leaking storage details into task resolution.
package capabilityregistry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var (
	ErrBlobNotFound  = errors.New("capability blob not found")
	ErrBlobTooLarge  = errors.New("capability blob exceeds size limit")
	ErrBlobIntegrity = errors.New("capability blob integrity check failed")
)

// MaxBundleBytes is the largest uncompressed Skill Bundle accepted by the
// registry. JSON-RPC has a lower HTTP request envelope limit; imports and
// future multipart APIs may use the full Bundle limit.
const MaxBundleBytes int64 = 4 << 20

type Blob struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type BlobStore interface {
	Put(context.Context, io.Reader, int64) (Blob, error)
	Open(context.Context, string) (io.ReadCloser, Blob, error)
}

// FileBlobStore is a test-only implementation. The Control Plane production
// composition must use S3 so capability artifacts are never local-disk state.
type FileBlobStore struct{ root string }

// NewFileBlobStore creates a local-directory BlobStore for unit and integration tests.
func NewFileBlobStore(root string) (*FileBlobStore, error) {
	if root == "" {
		return nil, errors.New("blob root is required")
	}
	if err := os.MkdirAll(filepath.Join(root, "sha256"), 0o700); err != nil {
		return nil, fmt.Errorf("create blob directory: %w", err)
	}
	return &FileBlobStore{root: root}, nil
}

func (store *FileBlobStore) Put(ctx context.Context, source io.Reader, maxBytes int64) (Blob, error) {
	if store == nil || source == nil || maxBytes <= 0 {
		return Blob{}, ErrInvalid
	}
	reader := io.LimitReader(source, maxBytes+1)
	content, err := io.ReadAll(reader)
	if err != nil {
		return Blob{}, fmt.Errorf("read capability blob: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Blob{}, err
	}
	if int64(len(content)) > maxBytes {
		return Blob{}, ErrBlobTooLarge
	}
	sum := sha256.Sum256(content)
	blob := Blob{SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	path := filepath.Join(store.root, "sha256", blob.SHA256)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if errors.Is(err, os.ErrExist) {
		return blob, nil
	}
	if err != nil {
		return Blob{}, fmt.Errorf("create immutable capability blob: %w", err)
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return Blob{}, fmt.Errorf("write capability blob: %w", err)
	}
	if err := file.Close(); err != nil {
		return Blob{}, fmt.Errorf("close capability blob: %w", err)
	}
	return blob, nil
}

func (store *FileBlobStore) Open(ctx context.Context, digest string) (io.ReadCloser, Blob, error) {
	if store == nil || len(digest) != 64 || !isHex(digest) {
		return nil, Blob{}, ErrBlobNotFound
	}
	if err := ctx.Err(); err != nil {
		return nil, Blob{}, err
	}
	file, err := os.Open(filepath.Join(store.root, "sha256", digest))
	if errors.Is(err, os.ErrNotExist) {
		return nil, Blob{}, ErrBlobNotFound
	}
	if err != nil {
		return nil, Blob{}, fmt.Errorf("open capability blob: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, Blob{}, err
	}
	return file, Blob{SHA256: digest, Size: info.Size()}, nil
}

func isHex(value string) bool {
	_, err := hex.DecodeString(value)
	return err == nil
}
