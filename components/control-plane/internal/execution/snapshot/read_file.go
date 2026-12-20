package runtimesnapshot

import (
	"context"
	"encoding/json"
	"fmt"
)

// ReadFile 验证已发布清单和指定文件的摘要，避免查看对话时下载整个运行恢复包。
// 调用者必须先验证 Task 当前授权；本服务只负责对象完整性。
func (s *Service) ReadFile(ctx context.Context, snapshotID, path string) ([]byte, ManifestEntry, Manifest, error) {
	record, found, err := s.catalog.Get(ctx, snapshotID)
	if err != nil {
		return nil, ManifestEntry{}, Manifest{}, err
	}
	if !found {
		return nil, ManifestEntry{}, Manifest{}, ErrNotFound
	}
	if record.Status != SnapshotReady || verifyManifest(record.Manifest) != nil {
		return nil, ManifestEntry{}, Manifest{}, ErrInvalid
	}
	body, err := s.readVerified(ctx, record.ManifestSHA256)
	if err != nil {
		return nil, ManifestEntry{}, Manifest{}, err
	}
	var manifest Manifest
	if json.Unmarshal(body, &manifest) != nil || !manifestsEqual(manifest, record.Manifest) {
		return nil, ManifestEntry{}, Manifest{}, ErrInvalid
	}
	for _, entry := range manifest.Entries {
		if entry.Path == path {
			content, err := s.readVerified(ctx, entry.SHA256)
			if err != nil {
				return nil, entry, manifest, err
			}
			if int64(len(content)) != entry.Size {
				return nil, entry, manifest, fmt.Errorf("%w: file size differs", ErrInvalid)
			}
			return content, entry, manifest, nil
		}
	}
	return nil, ManifestEntry{}, manifest, ErrNotFound
}
