package skillworkspace

import (
	"context"
	"errors"
	"strings"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// SaveFilesRequest 以显式 CAS 创建或替换完整 Skill 树，不覆盖并发人工编辑。
type SaveFilesRequest struct {
	WorkspaceID      string
	CapabilityID     string
	Scope            registry.Scope
	Name             string
	DisplayName      string
	Owner            string
	Files            []File
	ExpectedRevision uint64
}

// SaveFiles 在同一次工作区 CAS 中保存完整有效文件树，并更新当前运行快照。
func (s *Service) SaveFiles(ctx context.Context, principal identity.Principal, request SaveFilesRequest) (Draft, error) {
	if s.registry == nil {
		return Draft{}, ErrInvalid
	}
	value, err := s.filesTarget(ctx, principal, request)
	if err != nil {
		return Draft{}, err
	}
	value.Files = normalizeFiles(request.Files)
	value.SourceKind, value.UploadEvidence = SourcePlatform, nil
	compiled, err := s.compiler.Compile(bundleFiles(value.Files))
	if err != nil || compiled.Metadata.Name != value.Name {
		return Draft{}, ErrInvalid
	}
	if preferred := strings.TrimSpace(compiled.Metadata.Version); preferred != "" && !strings.HasPrefix(preferred, "0.0.0-training.") && !registry.IsEmployeeInternalSkillName(value.Name) {
		return s.storeCurrentWithVersion(ctx, principal, value, request.ExpectedRevision, preferred)
	}
	return s.storeCurrent(ctx, principal, value, request.ExpectedRevision)
}

func (s *Service) filesTarget(ctx context.Context, principal identity.Principal, request SaveFilesRequest) (Draft, error) {
	value, err := newFilesTarget(principal, request)
	if err != nil {
		return Draft{}, err
	}
	if value.ID == "" {
		value.ID = capabilityID(value.Scope, value.WorkspaceID, value.Name)
		id, err := s.savedIdentity(ctx, principal, value)
		if err != nil {
			return Draft{}, err
		}
		value.ID = id
	}
	current, err := s.Get(ctx, principal, GetRequest{WorkspaceID: value.WorkspaceID, CapabilityID: value.ID})
	if errors.Is(err, ErrNotFound) {
		if request.ExpectedRevision != 0 {
			return Draft{}, ErrRevisionConflict
		}
		value.CreatedAt = s.now().UTC()
		return value, nil
	}
	if err != nil {
		return Draft{}, err
	}
	if current.Name != value.Name || current.WorkspaceID != value.WorkspaceID {
		return Draft{}, ErrInvalid
	}
	if current.Revision != request.ExpectedRevision {
		return Draft{}, ErrRevisionConflict
	}
	current.Scope, current.DisplayName = value.Scope, value.DisplayName
	return current, nil
}

func newFilesTarget(principal identity.Principal, request SaveFilesRequest) (Draft, error) {
	create := CreateRequest{Scope: request.Scope, WorkspaceID: strings.TrimSpace(request.WorkspaceID), Name: strings.TrimSpace(request.Name), DisplayName: strings.TrimSpace(request.DisplayName), Owner: strings.TrimSpace(request.Owner)}
	if validateCreate(create) != nil {
		return Draft{}, ErrInvalid
	}
	if !canEditScope(principal, create.Scope, create.WorkspaceID) {
		return Draft{}, ErrForbidden
	}
	id := strings.TrimSpace(request.CapabilityID)
	if id != "" && !registry.ValidCapabilityID(id) {
		return Draft{}, ErrInvalid
	}
	value := Draft{ID: id, Scope: create.Scope, WorkspaceID: create.WorkspaceID, OwnerUserID: principal.SubjectID, Name: create.Name, DisplayName: create.DisplayName, Owner: create.Owner, SourceKind: SourcePlatform}
	return value, nil
}
