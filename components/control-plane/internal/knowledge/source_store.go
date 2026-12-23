package knowledge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// SourceObjectStore is the private object boundary used by Fusion to retain
// drafts and immutable published sources. Browser, Task and Sandbox code never
// receive its credentials or object keys.
type SourceObjectStore interface {
	Put(context.Context, string, []byte, string) (string, error)
	Get(context.Context, string, int64) ([]byte, error)
}

type S3SourceObjectConfig struct {
	Endpoint, Bucket, AccessKey, SecretKey, Region string
	Secure                                         bool
}

type S3SourceObjectStore struct {
	client *minio.Client
	bucket string
}

func NewS3SourceObjectStore(config S3SourceObjectConfig) (*S3SourceObjectStore, error) {
	parsed, err := url.Parse(strings.TrimSpace(config.Endpoint))
	if err != nil || parsed.Host == "" || parsed.Path != "" && parsed.Path != "/" || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(config.Bucket) == "" || config.AccessKey == "" || config.SecretKey == "" {
		return nil, ErrInvalid
	}
	secure := config.Secure
	if parsed.Scheme == "https" {
		secure = true
	}
	client, err := minio.New(parsed.Host, &minio.Options{Creds: credentials.NewStaticV4(config.AccessKey, config.SecretKey, ""), Secure: secure, Region: strings.TrimSpace(config.Region)})
	if err != nil {
		return nil, err
	}
	return &S3SourceObjectStore{client: client, bucket: strings.TrimSpace(config.Bucket)}, nil
}

func (s *S3SourceObjectStore) Put(ctx context.Context, key string, content []byte, contentType string) (string, error) {
	key = strings.TrimSpace(key)
	if s == nil || s.client == nil || key == "" || len(content) == 0 || !strings.HasPrefix(key, "org/") || strings.Contains(key, "..") {
		return "", ErrInvalid
	}
	digest := sha256.Sum256(content)
	written, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(content), int64(len(content)), minio.PutObjectOptions{ContentType: contentType, UserMetadata: map[string]string{"sha256": hex.EncodeToString(digest[:])}})
	if err != nil {
		return "", fmt.Errorf("%w: store knowledge source: %v", ErrBackendUnavailable, err)
	}
	if written.Size != int64(len(content)) {
		return "", errors.New("knowledge source object size mismatch")
	}
	return hex.EncodeToString(digest[:]), nil
}

func (s *S3SourceObjectStore) Get(ctx context.Context, key string, maxBytes int64) ([]byte, error) {
	key = strings.TrimSpace(key)
	if s == nil || s.client == nil || key == "" || maxBytes < 1 || !strings.HasPrefix(key, "org/") || strings.Contains(key, "..") {
		return nil, ErrInvalid
	}
	object, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("%w: read knowledge source: %v", ErrBackendUnavailable, err)
	}
	defer object.Close()
	info, err := object.Stat()
	if err != nil {
		return nil, fmt.Errorf("%w: stat knowledge source: %v", ErrBackendUnavailable, err)
	}
	if info.Size < 0 || info.Size > maxBytes {
		return nil, ErrInvalid
	}
	content, err := io.ReadAll(io.LimitReader(object, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read knowledge source: %v", ErrBackendUnavailable, err)
	}
	if int64(len(content)) > maxBytes {
		return nil, ErrInvalid
	}
	return content, nil
}

type memorySourceObjectStore struct{ values map[string][]byte }

func newMemorySourceObjectStore() *memorySourceObjectStore {
	return &memorySourceObjectStore{values: map[string][]byte{}}
}
func (s *memorySourceObjectStore) Put(_ context.Context, key string, content []byte, _ string) (string, error) {
	if key == "" || len(content) == 0 {
		return "", ErrInvalid
	}
	s.values[key] = append([]byte(nil), content...)
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:]), nil
}
func (s *memorySourceObjectStore) Get(_ context.Context, key string, maxBytes int64) ([]byte, error) {
	content, ok := s.values[key]
	if !ok {
		return nil, ErrNotFound
	}
	if maxBytes < 1 || int64(len(content)) > maxBytes {
		return nil, ErrInvalid
	}
	return append([]byte(nil), content...), nil
}

// Delete 用于受管材料缓存的到期清理，不删除报告、知识库或任意目录。
func (s *S3SourceObjectStore) Delete(ctx context.Context, key string) error {
	if s == nil || s.client == nil || !strings.HasPrefix(key, "org/group-materials/") || strings.Contains(key, "..") {
		return ErrInvalid
	}
	return s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
}

func (s *memorySourceObjectStore) Delete(_ context.Context, key string) error {
	if !strings.HasPrefix(key, "org/group-materials/") {
		return ErrInvalid
	}
	delete(s.values, key)
	return nil
}
