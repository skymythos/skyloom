package skillworkspace

import (
	"context"
	"errors"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

// SaveRequest 完成当前 Skill 的校验与保存，可见性保留来源工作区。
type SaveRequest struct {
	WorkspaceID      string                   `json:"workspaceId"`
	CapabilityID     string                   `json:"capabilityId"`
	ExpectedRevision uint64                   `json:"expectedRevision"`
	Scope            capabilityregistry.Scope `json:"scope"`
	DisplayName      string                   `json:"displayName,omitempty"`
}

type currentRegistry interface {
	SaveCurrent(context.Context, identity.Principal, capabilityregistry.SaveCurrentRequest) (capabilityregistry.Capability, error)
}

// Save 仅在当前完整文件树有效且运行快照写入成功后返回成功。
func (s *Service) Save(ctx context.Context, principal identity.Principal, request SaveRequest) (Draft, error) {
	if s.registry == nil {
		return Draft{}, ErrInvalid
	}
	value, err := s.Get(ctx, principal, GetRequest{WorkspaceID: request.WorkspaceID, CapabilityID: request.CapabilityID})
	if err != nil {
		return Draft{}, err
	}
	if request.ExpectedRevision != value.Revision {
		return Draft{}, ErrRevisionConflict
	}
	if request.Scope != capabilityregistry.ScopePublic && request.Scope != capabilityregistry.ScopeWorkspace || value.WorkspaceID == "" {
		return Draft{}, ErrInvalid
	}
	value.Scope = request.Scope
	if strings.TrimSpace(request.DisplayName) != "" {
		value.DisplayName = strings.TrimSpace(request.DisplayName)
	}
	compiled, compileErr := s.compiler.Compile(bundleFiles(value.Files))
	if compileErr != nil || compiled.Metadata.Name != value.Name {
		return Draft{}, ErrInvalid
	}
	if preferred := strings.TrimSpace(compiled.Metadata.Version); preferred != "" && !strings.HasPrefix(preferred, "0.0.0-training.") && !capabilityregistry.IsEmployeeInternalSkillName(value.Name) {
		return s.storeCurrentWithVersion(ctx, principal, value, request.ExpectedRevision, preferred)
	}
	return s.storeCurrent(ctx, principal, value, request.ExpectedRevision)
}

func (s *Service) storeCurrent(ctx context.Context, principal identity.Principal, value Draft, expected uint64) (Draft, error) {
	return s.storeCurrentWithVersion(ctx, principal, value, expected, "")
}

func (s *Service) storeCurrentWithVersion(ctx context.Context, principal identity.Principal, value Draft, expected uint64, preferredVersion string) (Draft, error) {
	if expected == 0 {
		var err error
		value, err = s.publishedOrigin(ctx, principal, value)
		if err != nil {
			return Draft{}, err
		}
	}
	compiled, compileErr := s.compiler.Compile(bundleFiles(value.Files))
	validation := validationFromResult(compiled, compileErr)
	if compileErr == nil && compiled.Metadata.Name != value.Name {
		validation.Valid = false
		validation.Errors = append(validation.Errors, "SKILL.md: name does not match Skill identity")
	}
	value.Validation, value.UpdatedAt, value.UpdatedBy = &validation, s.now().UTC(), principal.SubjectID
	value.RuntimeRevision = max(value.RuntimeRevision, expected) + 1
	if !validation.Valid || s.registry == nil || value.WorkspaceID == "" {
		return s.repository.Store(ctx, value, expected)
	}
	return s.storeRuntime(ctx, principal, value, expected, preferredVersion)
}

func (s *Service) storeRuntime(ctx context.Context, principal identity.Principal, value Draft, expected uint64, preferredVersion string) (Draft, error) {
	registry, ok := s.registry.(currentRegistry)
	if !ok {
		return Draft{}, ErrInvalid
	}
	repository, ok := s.repository.(storingRepository)
	if !ok {
		return Draft{}, ErrInvalid
	}
	var syncErr error
	stored, err := repository.StoreWith(ctx, value, expected, func(stored Draft) error {
		_, syncErr = registry.SaveCurrent(ctx, principal, capabilityregistry.SaveCurrentRequest{CapabilityID: stored.ID, Scope: stored.Scope, WorkspaceID: stored.WorkspaceID, OwnerUserID: stored.OwnerUserID, CreatedAt: stored.CreatedAt, Name: stored.Name, DisplayName: stored.DisplayName, Owner: stored.Owner, Revision: stored.RuntimeRevision, Files: bundleFiles(stored.Files), PreferredVersion: preferredVersion})
		if errors.Is(syncErr, capabilityregistry.ErrRevisionConflict) {
			return syncErr
		}
		// 普通存储故障保留可重试的编辑树；CAS 拒绝必须回滚本次草稿与审计。
		return nil
	})
	if err != nil {
		return Draft{}, err
	}
	if syncErr != nil {
		return Draft{}, syncErr
	}
	return stored, nil
}

func editableCapabilityVersion(capability capabilityregistry.Capability) string {
	if preview := strings.TrimSpace(capability.Tags["preview"]); preview != "" {
		return preview
	}
	return strings.TrimSpace(capability.Tags["latest"])
}

func editableWorkspaceDraft(principal identity.Principal, value Draft, workspaceID string) (Draft, error) {
	if !activeDraftIdentity(value) {
		return Draft{}, ErrNotFound
	}
	if value.Scope != capabilityregistry.ScopePublic || value.WorkspaceID != "" {
		return value, nil
	}
	if !principal.IsPlatformAdmin() || !principal.CanWriteWorkspace(workspaceID) {
		return Draft{}, ErrForbidden
	}
	value.WorkspaceID = workspaceID
	return value, nil
}

func (s *Service) deleteCurrent(ctx context.Context, principal identity.Principal, value Draft) error {
	if s.registry == nil {
		return nil
	}
	current, err := s.registry.GetManaged(ctx, principal, value.Scope, value.WorkspaceID, capabilityregistry.KindSkill, value.Name)
	if errors.Is(err, capabilityregistry.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	revision := uint64(0)
	if current.Draft != nil {
		revision = current.Draft.Revision
	}
	return s.registry.Delete(ctx, principal, capabilityregistry.DeleteRequest{Scope: current.Scope, WorkspaceID: current.WorkspaceID, Kind: current.Kind, Name: current.Name, SourceRevision: max(value.RuntimeRevision, value.Revision) + 1, ExpectedDraftRevision: revision, ExpectedTagRevision: current.TagRevision})
}

func zipPreferredVersion(version string) string {
	if trimmed := strings.TrimSpace(version); trimmed != "" {
		return trimmed
	}
	return "1.0.0"
}

func matchingActiveRelease(releases []capabilityregistry.Release, version string) (capabilityregistry.Release, bool) {
	for i := range releases {
		if releases[i].Version == version && releases[i].YankedAt == nil {
			return releases[i], true
		}
	}
	return capabilityregistry.Release{}, false
}

func (s *Service) idempotentPublishResult(ctx context.Context, principal identity.Principal, value Draft, existing capabilityregistry.Capability, version string, compiled skillbundle.Result) (PublishResult, bool, error) {
	matched, found := matchingActiveRelease(existing.Releases, version)
	if !found || matched.SHA256 != compiled.SHA256 {
		return PublishResult{}, false, nil
	}
	validation := validationFromResult(compiled, nil)
	value.Validation = &validation
	if !existing.Deleted && existing.Tags["latest"] == version && existing.Tags["published"] == version && existing.Tags["preview"] == "" && existing.Draft == nil {
		return PublishResult{Draft: value, Capability: existing}, true, nil
	}
	if !existing.Deleted && existing.Tags["latest"] == version && existing.Tags["preview"] == "" && existing.Draft == nil {
		// Upgrade legacy published releases without advancing SourceRevision.
		if cur, ok := s.registry.(currentRegistry); ok && value.WorkspaceID != "" {
			if updated, err := cur.SaveCurrent(ctx, principal, capabilityregistry.SaveCurrentRequest{
				CapabilityID:     value.ID,
				Scope:            value.Scope,
				WorkspaceID:      value.WorkspaceID,
				OwnerUserID:      value.OwnerUserID,
				CreatedAt:        value.CreatedAt,
				Name:             value.Name,
				DisplayName:      value.DisplayName,
				Owner:            value.Owner,
				Revision:         max(value.RuntimeRevision, existing.SourceRevision),
				Files:            bundleFiles(value.Files),
				PreferredVersion: version,
				MarkPublished:    true,
			}); err == nil {
				return PublishResult{Draft: value, Capability: updated}, true, nil
			}
		}
		return PublishResult{Draft: value, Capability: existing}, true, nil
	}
	cur, ok := s.registry.(currentRegistry)
	if !ok || value.WorkspaceID == "" {
		return PublishResult{}, false, nil
	}
	updated, err := cur.SaveCurrent(ctx, principal, capabilityregistry.SaveCurrentRequest{
		CapabilityID:     value.ID,
		Scope:            value.Scope,
		WorkspaceID:      value.WorkspaceID,
		OwnerUserID:      value.OwnerUserID,
		CreatedAt:        value.CreatedAt,
		Name:             value.Name,
		DisplayName:      value.DisplayName,
		Owner:            value.Owner,
		Revision:         max(value.RuntimeRevision, existing.SourceRevision) + 1,
		Files:            bundleFiles(value.Files),
		PreferredVersion: version,
		MarkPublished:    true,
	})
	if err != nil {
		return PublishResult{}, true, err
	}
	return PublishResult{Draft: value, Capability: updated}, true, nil
}
