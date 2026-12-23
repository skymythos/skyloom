package knowledge

import (
	"context"
	"path"
	"strings"

	"github.com/minio/minio-go/v7"
)

// DeleteDiagnosticExecution 仅清理私有诊断执行正文，不扩展群组材料 Delete 的权限。
func (s *S3SourceObjectStore) DeleteDiagnosticExecution(ctx context.Context, key string) error {
	if s == nil || s.client == nil || !diagnosticExecutionObjectKey(key) {
		return ErrInvalid
	}
	return s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
}

func (s *memorySourceObjectStore) DeleteDiagnosticExecution(_ context.Context, key string) error {
	if s == nil || !diagnosticExecutionObjectKey(key) {
		return ErrInvalid
	}
	delete(s.values, key)
	return nil
}

func diagnosticExecutionObjectKey(key string) bool {
	const prefix = "org/diagnostic-executions/"
	return strings.HasPrefix(key, prefix) && len(key) > len(prefix) && path.Clean(key) == key && !strings.ContainsAny(key, "\\\x00")
}
