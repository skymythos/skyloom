package assetlibrary

import (
	"context"
	"encoding/json"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// draftTarget 读取要写草稿的资产，并检查范围、维护权限、状态和修订号。
func (s *Service) draftTarget(ctx context.Context, principal identity.Principal, assetID string, scope Scope, expectedRevision uint64) (Asset, error) {
	if !scope.Valid() {
		return Asset{}, ErrInvalid
	}
	value, err := s.loadAsset(ctx, strings.TrimSpace(assetID))
	if err != nil {
		return Asset{}, err
	}
	if scope != value.Scope {
		return Asset{}, ErrStaleScope
	}
	if !canMaintain(principal, value) {
		return Asset{}, ErrForbidden
	}
	if value.Status == StatusDeleted {
		return Asset{}, ErrNotFound
	}
	if expectedRevision != value.Revision {
		return Asset{}, ErrRevisionConflict
	}
	return value, nil
}

// writeDraft 用已归一化的内容替换草稿，修订号加一。
func (s *Service) writeDraft(ctx context.Context, principal identity.Principal, value Asset, content json.RawMessage, action string) (Asset, error) {
	now := s.now().UTC()
	next := value.clone()
	next.Revision++
	next.UpdatedAt = now
	next.Draft = &Draft{Content: content, Revision: next.Revision, UpdatedBy: principal.SubjectID, UpdatedAt: now}
	saved, err := s.saveAsset(ctx, next, value.Revision, action)
	saved.refreshDraftProjection()
	return saved, err
}
