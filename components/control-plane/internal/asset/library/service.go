package assetlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

type Service struct {
	namespaceGuarded    bool
	namespaceGate       *sync.Mutex
	secretCipher        SecretCipher
	repository          Repository
	now                 func() time.Time
	agentCapabilities   AgentCapabilityValidator
	agentModels         AgentModelRecommendationValidator
	mcpPolicy           mcpPolicy
	packages            capabilityregistry.BlobStore
	registrySkills      RegistrySkillSource
	builtinPolicyStore  BuiltinMCPPolicyStore
	mcpAssetPolicyStore MCPAssetPolicyStore
	agentRoleTagStore   AgentRoleTagStore
}

// AgentCapabilityValidator keeps the Capability Registry outside this
// aggregate while allowing managed Role releases to be checked at publish.
// It intentionally receives only immutable references, never credentials.
type AgentCapabilityValidator interface {
	ValidateManagedRoleCapabilities(context.Context, identity.Principal, string, []ManagedCapabilityReference) error
}

type AgentModelRecommendationValidator interface {
	ValidateManagedRoleModel(context.Context, identity.Principal, ManagedModelRecommendation, string) error
}

type CreateRequest struct {
	SaveCurrent bool   `json:"-"`
	Kind        Kind   `json:"kind"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Content     []byte `json:"content"`
	Scope       Scope  `json:"scope,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
}

type SaveDraftRequest struct {
	SaveCurrent      bool   `json:"-"`
	TargetScope      Scope  `json:"targetScope,omitempty"`
	WorkspaceID      string `json:"workspaceId,omitempty"`
	DisplayName      string `json:"displayName,omitempty"`
	AssetID          string `json:"assetId"`
	Scope            Scope  `json:"scope"`
	Content          []byte `json:"content"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type PromoteRequest struct {
	AssetID          string `json:"assetId"`
	FromScope        Scope  `json:"fromScope"`
	TargetScope      Scope  `json:"targetScope"`
	WorkspaceID      string `json:"workspaceId,omitempty"`
	Version          string `json:"version"`
	Notes            string `json:"notes"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type PublishRequest struct {
	AssetID string `json:"assetId"`
	Scope   Scope  `json:"scope"`

	Version          string `json:"version"`
	Notes            string `json:"notes"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type ListRequest struct {
	Scope       Scope  `json:"scope"`
	Kind        Kind   `json:"kind,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
}

type LifecycleRequest struct {
	DeleteSaved      bool   `json:"-"`
	AssetID          string `json:"assetId"`
	Scope            Scope  `json:"scope"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

func New(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &Service{namespaceGate: &sync.Mutex{}, repository: repository, now: time.Now, mcpPolicy: defaultMCPPolicy, builtinPolicyStore: NewMemoryBuiltinMCPPolicyStore(), mcpAssetPolicyStore: NewMemoryMCPAssetPolicyStore(), agentRoleTagStore: NewMemoryAgentRoleTagStore()}, nil
}

// Create 在当前用户可写的工作区中创建资产。
func (s *Service) Create(ctx context.Context, principal identity.Principal, request CreateRequest) (Asset, error) {
	request = trimCreate(request)
	if request.Scope == "" {
		request.Scope = ScopeWorkspace
	}
	if !request.Scope.Valid() || principal.SubjectID == "" || !validKind(request.Kind) || !namePattern.MatchString(request.Name) || request.DisplayName == "" {
		return Asset{}, ErrInvalid
	}
	if !principal.CanWriteWorkspace(request.WorkspaceID) {
		return Asset{}, ErrForbidden
	}
	if s.shouldGuardNamespace(request.Kind) {
		return s.withMCPNamespace(ctx, request.Kind, func(locked *Service) (Asset, error) {
			return locked.createRequestedAsset(ctx, principal, request)
		})
	}
	return s.createRequestedAsset(ctx, principal, request)
}

func (s *Service) createRequestedAsset(ctx context.Context, principal identity.Principal, request CreateRequest) (Asset, error) {
	content, err := s.prepareCreateContent(request)
	if err != nil {
		return Asset{}, err
	}
	now := s.now().UTC()
	value := Asset{ID: uuid.NewString(), Kind: request.Kind, Name: request.Name, DisplayName: request.DisplayName, Scope: request.Scope, Status: StatusActive, AuthorUserID: principal.SubjectID, Draft: &Draft{Content: content, Revision: 1, UpdatedBy: principal.SubjectID, UpdatedAt: now}, Releases: []Release{}, MaintainerUserIDs: []string{}, Revision: 1, CreatedAt: now, UpdatedAt: now}
	value.OriginWorkspaceID = request.WorkspaceID
	value.MaintenanceWorkspaceID = request.WorkspaceID
	if request.SaveCurrent && (!packageKinds[value.Kind] || string(content) != "{}") {
		if err = s.freezeCurrent(ctx, principal, &value); err != nil {
			return Asset{}, err
		}
	}
	if err = s.validateMCPNamespace(ctx, principal, value, content); err != nil {
		return Asset{}, err
	}
	return s.createAsset(ctx, value)
}

func (s *Service) prepareCreateContent(request CreateRequest) (json.RawMessage, error) {
	if request.Kind == KindMCP {
		content, err := applyOAuthSecretActions(request.Content, nil)
		if err != nil {
			return nil, err
		}
		request.Content = content
	}
	prepared, err := freezeManagedDisplayName(request.Kind, request.Content, request.DisplayName)
	if err != nil {
		return nil, err
	}
	return s.createContent(request.Kind, prepared)
}

func (s *Service) Get(ctx context.Context, p identity.Principal, id string) (Asset, error) {
	value, err := s.GetForExecution(ctx, p, id)
	return PublicAsset(value), err
}

// GetForExecution 仅供内部已授权执行装配使用；HTTP 和目录必须使用 Get 的安全投影。
func (s *Service) GetForExecution(ctx context.Context, principal identity.Principal, assetID string) (Asset, error) {
	value, err := s.loadAssetOrProjectedSkill(ctx, principal, assetID)
	if err != nil {
		return Asset{}, err
	}
	if value.Status == StatusDeleted {
		return Asset{}, ErrNotFound
	}
	if value.Builtin {
		if err := s.AuthorizeBuiltinAsset(ctx, value.ID); err != nil {
			return Asset{}, err
		}
	}
	if !canRead(principal, value) {
		return Asset{}, ErrForbidden
	}
	if !visibleToReader(principal, value) {
		return Asset{}, ErrNotFound
	}
	return projectForReader(principal, value), nil
}

func (s *Service) GetActive(ctx context.Context, principal identity.Principal, assetID string) (Asset, error) {
	value, err := s.Get(ctx, principal, assetID)
	if err != nil {
		return Asset{}, err
	}
	if value.Status != StatusActive {
		return Asset{}, ErrNotFound
	}
	return value, nil
}

func (s *Service) List(ctx context.Context, principal identity.Principal, request ListRequest) ([]Asset, error) {
	if principal.SubjectID == "" || !request.Scope.Valid() || request.Kind != "" && !validKind(request.Kind) {
		return nil, ErrInvalid
	}
	filter := ListFilter{Scope: request.Scope, Kind: request.Kind}
	switch request.Scope {
	case ScopeWorkspace:
		filter.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
		if filter.WorkspaceID == "" || !principal.IsPlatformAdmin() && !principal.CanAccessWorkspace(filter.WorkspaceID) {
			return nil, ErrForbidden
		}
	case ScopePublic:
	}
	values, err := s.repository.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	visible := make([]Asset, 0, len(values))
	for _, value := range values {
		value, err = transformAssetSecrets(ctx, value, s.secretCipher, false)
		if err != nil {
			return nil, err
		}
		if value.Builtin {
			if err := s.AuthorizeBuiltinAsset(ctx, value.ID); errors.Is(err, ErrForbidden) {
				continue
			} else if err != nil {
				return nil, err
			}
		}
		if visibleToReader(principal, value) && !isHiddenInternalSkillAsset(value) {
			visible = append(visible, PublicAsset(projectForReader(principal, value)))
		}
	}
	return s.withRegistrySkills(ctx, principal, request, visible)
}

// 公开目录只暴露发布快照。维护者仍能通过同一读取接口继续编辑自己的 Draft。
func visibleToReader(principal identity.Principal, value Asset) bool {
	if value.Scope != ScopePublic || canMaintain(principal, value) {
		return true
	}
	return value.Status == StatusActive && slices.ContainsFunc(value.Releases, func(release Release) bool { return release.Scope == ScopePublic })
}

func projectForReader(principal identity.Principal, value Asset) Asset {
	value.refreshDraftProjection()
	if value.Scope == ScopePublic && !canMaintain(principal, value) {
		value.Draft = nil
		value.HasDraftChanges = false
		value.Revision = 0
		publicReleases := make([]Release, 0, len(value.Releases))
		for _, release := range value.Releases {
			if release.Scope == ScopePublic {
				publicReleases = append(publicReleases, release)
			}
		}
		value.Releases = publicReleases
		for _, release := range value.Releases {
			if release.Version == value.LatestVersion {
				value.UpdatedAt, value.UpdatedBy = release.PublishedAt, release.PublishedBy
				break
			}
		}
	}
	return value
}

// SaveDraft 保存编辑内容；HTTP 调用开启 SaveCurrent，在同一 CAS 中更新可用快照和可见性。
// Skill 和 CLI 的包内容只能由 UploadPackage 编译并存储后写入。
func (s *Service) SaveDraft(ctx context.Context, principal identity.Principal, request SaveDraftRequest) (Asset, error) {
	if request.TargetScope != "" && (!request.SaveCurrent || !request.TargetScope.Valid()) {
		return Asset{}, ErrInvalid
	}
	value, err := s.draftTarget(ctx, principal, request.AssetID, request.Scope, request.ExpectedRevision)
	if err != nil {
		return Asset{}, err
	}
	if s.shouldGuardNamespace(value.Kind) {
		return s.withMCPNamespace(ctx, value.Kind, func(locked *Service) (Asset, error) { return locked.SaveDraft(ctx, principal, request) })
	}
	if packageKinds[value.Kind] {
		return Asset{}, ErrInvalid
	}
	name := strings.TrimSpace(request.DisplayName)
	if name == "" {
		parsed, parseErr := ParseAgentContent(request.Content)
		if parseErr == nil && parsed.ManagedRole != nil {
			name = parsed.ManagedRole.DisplayName
		}
		if name == "" {
			name = value.DisplayName
		}
	}
	if value.Kind == KindMCP {
		request.Content, err = applyOAuthSecretActions(request.Content, value.Draft.Content)
		if err != nil {
			return Asset{}, err
		}
	}
	prepared, err := freezeManagedDisplayName(value.Kind, request.Content, name)
	if err != nil {
		return Asset{}, err
	}
	content, _, err := normalizeContent(value.Kind, prepared, s.mcpPolicy)
	if err != nil {
		return Asset{}, err
	}
	if err = s.validateMCPNamespace(ctx, principal, value, content); err != nil {
		return Asset{}, err
	}
	if request.SaveCurrent {
		value.DisplayName = name
		return s.saveCurrent(ctx, principal, value, content, request.TargetScope, request.WorkspaceID, "asset.saved")
	}
	return s.writeDraft(ctx, principal, value, content, "draft.saved")
}

func (s *Service) DeleteDraft(ctx context.Context, principal identity.Principal, request LifecycleRequest) error {
	value, err := s.lifecycleTarget(ctx, principal, request)
	if err != nil {
		return err
	}
	if value.Builtin || !value.Scope.Valid() || !identity.CanMaintainResourceContext(ctx, principal, value.MaintenanceWorkspaceID, value.AuthorUserID) {
		return ErrForbidden
	}
	if value.Status == StatusDeleted || !request.DeleteSaved && (len(value.Releases) != 0 || value.Status != StatusActive) {
		return ErrInvalidTransition
	}
	next := value.clone()
	next.Revision++
	next.Status = StatusDeleted
	next.UpdatedAt = s.now().UTC()
	next.Draft.UpdatedBy = principal.SubjectID
	next.Draft.UpdatedAt = next.UpdatedAt
	_, err = s.saveAsset(ctx, next, value.Revision, "draft.deleted")
	return err
}

func (s *Service) DiscardDraft(ctx context.Context, principal identity.Principal, request LifecycleRequest) (Asset, error) {
	value, err := s.lifecycleTarget(ctx, principal, request)
	if err != nil {
		return Asset{}, err
	}
	if len(value.Releases) == 0 || value.LatestVersion == "" || value.Status == StatusDeleted {
		return Asset{}, ErrInvalidTransition
	}
	var latest *Release
	for index := range value.Releases {
		if value.Releases[index].Version == value.LatestVersion {
			latest = &value.Releases[index]
			break
		}
	}
	if latest == nil {
		return Asset{}, ErrInvalid
	}
	now := s.now().UTC()
	next := value.clone()
	next.Revision++
	next.UpdatedAt = now
	next.Draft = &Draft{Content: append([]byte(nil), latest.Content...), Revision: next.Revision, UpdatedBy: principal.SubjectID, UpdatedAt: now}
	saved, err := s.saveAsset(ctx, next, value.Revision, "draft.discarded")
	saved.refreshDraftProjection()
	return saved, err
}

func (s *Service) Unpublish(ctx context.Context, principal identity.Principal, request LifecycleRequest) (Asset, error) {
	value, err := s.lifecycleTarget(ctx, principal, request)
	if err != nil {
		return Asset{}, err
	}
	if value.Builtin || !value.Scope.Valid() || !identity.CanMaintainResourceContext(ctx, principal, value.MaintenanceWorkspaceID, value.AuthorUserID) {
		return Asset{}, ErrForbidden
	}
	if len(value.Releases) == 0 || value.Status != StatusActive {
		return Asset{}, ErrInvalidTransition
	}
	if value.Draft == nil {
		return Asset{}, ErrInvalid
	}
	next := value.clone()
	next.Revision++
	next.Status = StatusUnpublished
	next.UpdatedAt = s.now().UTC()
	next.Draft.UpdatedBy = principal.SubjectID
	next.Draft.UpdatedAt = next.UpdatedAt
	saved, err := s.saveAsset(ctx, next, value.Revision, "asset.unpublished")
	saved.refreshDraftProjection()
	return saved, err
}

func (s *Service) lifecycleTarget(ctx context.Context, principal identity.Principal, request LifecycleRequest) (Asset, error) {
	if !request.Scope.Valid() {
		return Asset{}, ErrInvalid
	}
	value, err := s.loadAsset(ctx, strings.TrimSpace(request.AssetID))
	if err != nil {
		return Asset{}, err
	}
	if request.Scope != value.Scope {
		return Asset{}, ErrStaleScope
	}
	if !canMaintain(principal, value) {
		return Asset{}, ErrForbidden
	}
	if request.ExpectedRevision != value.Revision {
		return Asset{}, ErrRevisionConflict
	}
	return value, nil
}

func (s *Service) Promote(ctx context.Context, principal identity.Principal, request PromoteRequest) (Asset, error) {
	if !request.FromScope.Valid() || !request.TargetScope.Valid() {
		return Asset{}, ErrInvalid
	}
	request.AssetID = strings.TrimSpace(request.AssetID)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.Version = strings.TrimSpace(strings.TrimPrefix(request.Version, "v"))
	request.Notes = strings.TrimSpace(request.Notes)
	value, err := s.loadAsset(ctx, request.AssetID)
	if err != nil {
		return Asset{}, err
	}
	if s.shouldGuardNamespace(value.Kind) {
		return s.withMCPNamespace(ctx, value.Kind, func(locked *Service) (Asset, error) { return locked.Promote(ctx, principal, request) })
	}
	if request.FromScope != value.Scope {
		return Asset{}, ErrStaleScope
	}
	if value.Status != StatusActive {
		return Asset{}, ErrInvalidTransition
	}
	if !nextScope(value.Scope, request.TargetScope) {
		return Asset{}, ErrInvalidTransition
	}
	if request.ExpectedRevision != value.Revision {
		return Asset{}, ErrRevisionConflict
	}
	if value.Draft == nil || request.Notes == "" || !semverPattern.MatchString(request.Version) || value.hasVersion(request.Version) {
		if value.hasVersion(request.Version) {
			return Asset{}, ErrVersionExists
		}
		return Asset{}, ErrInvalid
	}
	if !canPromote(principal, value, request) {
		return Asset{}, ErrForbidden
	}
	content, digest, err := normalizeContent(value.Kind, value.Draft.Content, s.mcpPolicy)
	if err != nil {
		return Asset{}, err
	}
	if err = s.validateRelease(ctx, principal, value, releaseCheck{version: request.Version}, content); err != nil {
		return Asset{}, err
	}
	now := s.now().UTC()
	next := value.clone()
	next.Revision++
	next.Scope = request.TargetScope
	releaseWorkspaceID := next.MaintenanceWorkspaceID
	next.Releases = append(next.Releases, Release{ID: uuid.NewString(), AssetID: next.ID, Version: request.Version, Scope: request.TargetScope, WorkspaceID: releaseWorkspaceID, Content: content, Digest: digest, Notes: request.Notes, PublishedBy: principal.SubjectID, PublishedAt: now})
	next.LatestVersion = request.Version
	next.TagRevision++
	next.Draft = &Draft{Content: append([]byte(nil), content...), Revision: next.Revision, UpdatedBy: principal.SubjectID, UpdatedAt: now}
	next.UpdatedAt = now
	return s.saveAsset(ctx, next, value.Revision, "asset.promoted")
}

func (s *Service) Publish(ctx context.Context, principal identity.Principal, request PublishRequest) (Asset, error) {
	if !request.Scope.Valid() {
		return Asset{}, ErrInvalid
	}
	request.AssetID = strings.TrimSpace(request.AssetID)
	request.Version = strings.TrimSpace(strings.TrimPrefix(request.Version, "v"))
	request.Notes = strings.TrimSpace(request.Notes)
	value, err := s.loadAsset(ctx, request.AssetID)
	if err != nil {
		return Asset{}, err
	}
	if s.shouldGuardNamespace(value.Kind) {
		return s.withMCPNamespace(ctx, value.Kind, func(locked *Service) (Asset, error) { return locked.Publish(ctx, principal, request) })
	}
	if request.Scope != value.Scope {
		return Asset{}, ErrStaleScope
	}
	if value.Status != StatusActive {
		return Asset{}, ErrInvalidTransition
	}
	if !canMaintain(principal, value) {
		return Asset{}, ErrForbidden
	}
	if request.ExpectedRevision != value.Revision {
		return Asset{}, ErrRevisionConflict
	}
	if value.Draft == nil || request.Notes == "" || !semverPattern.MatchString(request.Version) {
		return Asset{}, ErrInvalid
	}
	if value.hasVersion(request.Version) {
		return Asset{}, ErrVersionExists
	}
	content, digest, err := normalizeContent(value.Kind, value.Draft.Content, s.mcpPolicy)
	if err != nil {
		return Asset{}, err
	}
	if err = s.validateRelease(ctx, principal, value, releaseCheck{version: request.Version, matchCardVersion: true}, content); err != nil {
		return Asset{}, err
	}
	now := s.now().UTC()
	next := value.clone()
	next.Revision++
	releaseWorkspace := next.MaintenanceWorkspaceID
	next.Releases = append(next.Releases, Release{ID: uuid.NewString(), AssetID: next.ID, Version: request.Version, Scope: next.Scope, WorkspaceID: releaseWorkspace, Content: content, Digest: digest, Notes: request.Notes, PublishedBy: principal.SubjectID, PublishedAt: now})
	next.LatestVersion = request.Version
	next.TagRevision++
	next.UpdatedAt = now
	return s.saveAsset(ctx, next, value.Revision, "release.published")
}

// releaseCheck 声明发布版本和 Agent 卡片版本的匹配要求。
type releaseCheck struct {
	version          string
	matchCardVersion bool
}

// validateRelease 检查即将写入 Release 的内容：模板版本、Skill 和 CLI 包已存入 BlobStore、
// Agent 卡片版本与托管角色。Publish 和 Promote 共用它，两条路径的检查一致。
func (s *Service) validateRelease(ctx context.Context, principal identity.Principal, value Asset, check releaseCheck, content json.RawMessage) error {
	if err := validateTemplateRelease(value.Kind, value.Name, check.version, content); err != nil {
		return err
	}
	if packageKinds[value.Kind] {
		return s.requireStoredPackage(ctx, content)
	}
	if value.Kind != KindAgent {
		return s.validateMCPNamespace(ctx, principal, value, content)
	}
	if check.matchCardVersion {
		if err := matchAgentCardVersion(content, check.version); err != nil {
			return err
		}
	}
	return s.validateManagedRole(ctx, principal, value.MaintenanceWorkspaceID, content)
}

// matchAgentCardVersion 要求 A2A 卡片或托管角色中的版本等于发布版本。
func matchAgentCardVersion(content json.RawMessage, version string) error {
	parsed, err := ParseAgentContent(content)
	if err != nil {
		return err
	}
	contentVersion := ""
	if parsed.A2A != nil {
		contentVersion = strings.TrimSpace(strings.TrimPrefix(parsed.A2A.Version, "v"))
	} else if parsed.ManagedRole != nil {
		contentVersion = strings.TrimSpace(strings.TrimPrefix(parsed.ManagedRole.Version, "v"))
	}
	if contentVersion != version {
		return ErrInvalidAgentCard
	}
	return nil
}

func (s *Service) validateManagedRole(ctx context.Context, principal identity.Principal, workspaceID string, content []byte) error {
	parsed, err := ParseAgentContent(content)
	if err != nil || parsed.ExecutionKind != AgentExecutionManagedRole {
		return err
	}
	if s.agentCapabilities == nil {
		return ErrInvalid
	}
	if strings.TrimSpace(workspaceID) == "" {
		return ErrInvalid
	}
	if err = s.agentCapabilities.ValidateManagedRoleCapabilities(ctx, principal, workspaceID, parsed.ManagedRole.CapabilityRefs); err != nil {
		return err
	}
	role := parsed.ManagedRole
	if role.DefaultModel != nil {
		if s.agentModels == nil {
			return ErrInvalid
		}
		if err = s.agentModels.ValidateManagedRoleModel(ctx, principal, *role.DefaultModel, ""); err != nil {
			return err
		}
	}

	return nil
}

func canRead(principal identity.Principal, value Asset) bool {
	if principal.SubjectID == "" {
		return false
	}
	switch value.Scope {
	case ScopeWorkspace:
		return principal.IsPlatformAdmin() || principal.CanAccessWorkspace(value.MaintenanceWorkspaceID)
	case ScopePublic:
		return true
	default:
		return false
	}
}

func canMaintain(principal identity.Principal, value Asset) bool {
	if value.Builtin || !value.Scope.Valid() {
		return false
	}
	return principal.CanWriteWorkspace(value.MaintenanceWorkspaceID)
}

func canDelete(principal identity.Principal, value Asset) bool {
	return !value.Builtin && value.Scope.Valid() && principal.CanMaintainResource(value.MaintenanceWorkspaceID, value.AuthorUserID)
}

func canPromote(principal identity.Principal, value Asset, request PromoteRequest) bool {
	return value.Scope == ScopeWorkspace && request.TargetScope == ScopePublic && (request.WorkspaceID == "" || request.WorkspaceID == value.MaintenanceWorkspaceID) && canMaintain(principal, value)
}
