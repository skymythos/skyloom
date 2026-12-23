package assetlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	workflowartifact "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring/artifact"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

// saveCurrent 在同一次 CAS 中保存内容、可见性和执行快照；维护工作区不会随可见性改变。
func (s *Service) saveCurrent(ctx context.Context, principal identity.Principal, value Asset, content json.RawMessage, target Scope, workspaceID, action string) (Asset, error) {
	next := value.clone()
	if err := next.setSavedVisibility(target, workspaceID); err != nil {
		return Asset{}, err
	}
	next.Status = StatusActive
	next.Revision++
	next.UpdatedAt = s.now().UTC()
	next.Draft = &Draft{Content: content, Revision: next.Revision, UpdatedBy: principal.SubjectID, UpdatedAt: next.UpdatedAt}
	if err := s.freezeCurrent(ctx, principal, &next); err != nil {
		return Asset{}, err
	}
	return s.saveAsset(ctx, next, value.Revision, action)
}

func (value *Asset) setSavedVisibility(target Scope, workspaceID string) error {
	if target == "" {
		target = value.Scope
	}
	if !target.Valid() {
		return ErrInvalid
	}
	if workspaceID != "" && workspaceID != value.MaintenanceWorkspaceID {
		return ErrForbidden
	}
	value.Scope = target
	return nil
}

// freezeCurrent 生成只供执行引用的快照标识，不要求用户选择版本或填写发布说明。
func (s *Service) freezeCurrent(ctx context.Context, principal identity.Principal, value *Asset) error {
	version := fmt.Sprintf("0.0.0-save.%d", value.Revision)
	for value.hasVersion(version) {
		version += ".0"
	}
	content := currentTemplateSnapshot(value.Kind, value.Draft.Content, version)
	if err := s.validateCurrent(ctx, principal, *value, content); err != nil {
		if (value.Kind == KindFlow || value.Kind == KindWorkNode) && errors.Is(err, ErrInvalid) {
			// 编辑过程可以保留不完整模板；清空当前可用指针，历史执行快照继续保留。
			value.LatestVersion = ""
			return nil
		}
		return err
	}
	value.Releases = append(value.Releases, Release{ID: uuid.NewString(), AssetID: value.ID, Version: version, Scope: value.Scope, WorkspaceID: value.MaintenanceWorkspaceID, Content: append(json.RawMessage(nil), content...), Digest: contentDigest(value.Kind, content), Notes: "Saved", PublishedBy: principal.SubjectID, PublishedAt: value.UpdatedAt})
	value.LatestVersion = version
	value.TagRevision++
	value.refreshDraftProjection()
	return nil
}

func (s *Service) validateCurrent(ctx context.Context, principal identity.Principal, value Asset, content json.RawMessage) error {
	switch value.Kind {
	case KindFlow:
		parsed, err := workflowartifact.ParseFlow(content)
		if err != nil || parsed.Name != value.Name || !flowregistry.ValidateSpec(parsed.Spec) {
			return ErrInvalid
		}
	case KindWorkNode:
		parsed, err := workflowartifact.ParseWorkNode(content)
		if err != nil || parsed.Name != value.Name {
			return ErrInvalid
		}
	case KindSkill, KindCLI:
		return s.requireStoredPackage(ctx, content)
	case KindAgent:
		return s.validateManagedRole(ctx, principal, value.MaintenanceWorkspaceID, content)
	}
	return nil
}
