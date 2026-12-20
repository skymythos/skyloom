package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/minio/minio-go/v7"
)

type sourceObjectStatStore interface {
	Stat(context.Context, string) (int64, string, error)
}

// Stat 只发 S3 HEAD，核对不可变对象的摘要元数据，不下载或持久化正文。
func (s *S3SourceObjectStore) Stat(ctx context.Context, key string) (int64, string, error) {
	if s == nil || s.client == nil || !strings.HasPrefix(key, "org/") || strings.Contains(key, "..") {
		return 0, "", ErrInvalid
	}
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, "", fmt.Errorf("%w: stat knowledge source: %w", ErrBackendUnavailable, err)
	}
	for name, value := range info.UserMetadata {
		if strings.EqualFold(name, "sha256") {
			return info.Size, value, nil
		}
	}
	return 0, "", ErrBackendUnavailable
}

func (s *memorySourceObjectStore) Stat(ctx context.Context, key string) (int64, string, error) {
	if err := ctx.Err(); err != nil {
		return 0, "", err
	}
	value, ok := s.values[key]
	if !ok {
		return 0, "", ErrNotFound
	}
	digest := sha256.Sum256(value)
	return int64(len(value)), hex.EncodeToString(digest[:]), nil
}

// StatDocumentSource 验证组织和摘要身份，未知大小保持错误语义，不能回退成零。
func (b *LightRAGBackend) StatDocumentSource(ctx context.Context, target BackendTarget, source BackendSource) (int64, error) {
	store, ok := b.sources.(sourceObjectStatStore)
	if !ok {
		return 0, ErrBackendUnavailable
	}
	prefix := "org/" + strings.TrimSpace(target.OrganizationID) + "/knowledge/"
	if target.OrganizationID == "" || !strings.HasPrefix(source.ObjectKey, prefix) || strings.Contains(source.ObjectKey, "..") {
		return 0, ErrForbidden
	}
	size, digest, err := store.Stat(ctx, source.ObjectKey)
	if err != nil {
		return 0, err
	}
	if size < 0 || size > 50<<20 || digest != source.SHA256 {
		return 0, ErrConflict
	}
	return size, nil
}
