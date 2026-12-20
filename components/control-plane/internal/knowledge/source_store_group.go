package knowledge

import (
	"context"
	"strings"

	"github.com/minio/minio-go/v7"
)

func groupContentPrefix(groupID string) (string, error) {
	if groupID == "" || strings.ContainsAny(groupID, "/\\.\x00\r\n") {
		return "", ErrInvalid
	}
	return "org/groupchats/" + groupID + "/", nil
}

// DeleteGroupContent 删除指定群的全部正文对象，包括未成功提交元数据的孤立写入；可安全重试。
func (s *S3SourceObjectStore) DeleteGroupContent(ctx context.Context, groupID string) error {
	prefix, err := groupContentPrefix(groupID)
	if err != nil {
		return err
	}
	return s.deleteScopedContent(ctx, prefix)
}

// DeleteGroupExecutionContent removes historical progress bodies for an explicitly selected group execution.
func (s *S3SourceObjectStore) DeleteGroupExecutionContent(ctx context.Context, executionID string) error {
	if _, err := groupContentPrefix(executionID); err != nil {
		return err
	}
	return s.deleteScopedContent(ctx, "org/group-progress/"+executionID+"/")
}

func (s *S3SourceObjectStore) DeleteGroupWorkContent(ctx context.Context, rootID string) error {
	if _, err := groupContentPrefix(rootID); err != nil {
		return err
	}
	return s.deleteScopedContent(ctx, "org/work-reports/"+rootID+"/")
}

func (s *S3SourceObjectStore) deleteScopedContent(ctx context.Context, prefix string) error {
	if s == nil || s.client == nil {
		return ErrInvalid
	}
	listingCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	for object := range s.client.ListObjects(listingCtx, s.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if object.Err != nil {
			return object.Err
		}
		if !strings.HasPrefix(object.Key, prefix) {
			return ErrInvalid
		}
		if err := s.client.RemoveObject(ctx, s.bucket, object.Key, minio.RemoveObjectOptions{}); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *memorySourceObjectStore) DeleteGroupContent(ctx context.Context, groupID string) error {
	prefix, err := groupContentPrefix(groupID)
	if err != nil {
		return err
	}
	return s.deleteScopedContent(ctx, prefix)
}

func (s *memorySourceObjectStore) DeleteGroupExecutionContent(ctx context.Context, executionID string) error {
	if _, err := groupContentPrefix(executionID); err != nil {
		return err
	}
	return s.deleteScopedContent(ctx, "org/group-progress/"+executionID+"/")
}

func (s *memorySourceObjectStore) DeleteGroupWorkContent(ctx context.Context, rootID string) error {
	if _, err := groupContentPrefix(rootID); err != nil {
		return err
	}
	return s.deleteScopedContent(ctx, "org/work-reports/"+rootID+"/")
}

func (s *memorySourceObjectStore) deleteScopedContent(ctx context.Context, prefix string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for key := range s.values {
		if strings.HasPrefix(key, prefix) {
			delete(s.values, key)
		}
	}
	return nil
}
