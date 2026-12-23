package skybotcapabilities

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// AssetReader 提供 MarketplaceAsset 资产的只读查询与安装包读取能力。
type AssetReader interface {
	GetActive(ctx context.Context, principal identity.Principal, assetID string) (assetlibrary.Asset, error)
	List(ctx context.Context, principal identity.Principal, request assetlibrary.ListRequest) ([]assetlibrary.Asset, error)
	GetInstallableSkillBundle(ctx context.Context, principal identity.Principal, request capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error)
}

// CapabilityReader 提供 Capability Registry 资产的只读列表与安装包读取能力。
type CapabilityReader interface {
	List(ctx context.Context, principal identity.Principal, request capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)
	GetInstallableSkillBundle(ctx context.Context, principal identity.Principal, request capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error)
}

// MCPRuntimeResolver 提供 MCP 个人参数解析与网关准备能力。
type MCPRuntimeResolver interface {
	ResolveRuntime(ctx context.Context, p identity.Principal, workspaceID, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error)
	ResolvePersonalForUse(ctx context.Context, p identity.Principal, request environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error)
	MCPGateway() *mcpgateway.Client
}

// SandboxReconciler 提供只读对账状态查询和非唤醒式同步能力。
type SandboxReconciler interface {
	ReconcileStatus(ctx context.Context, principal identity.Principal) (artifactruntime.ReconcileStatus, string, error)
	ReconcileArtifacts(ctx context.Context, principal identity.Principal, request artifactruntime.ReconcileRequest) (artifactruntime.ReconcileStatus, string, error)
}

// Config 组装 SkyBot 个人能力管理服务所需依赖。
type Config struct {
	Repository   Repository
	Assets       AssetReader
	Capabilities CapabilityReader
	MCPRuntime   MCPRuntimeResolver
	Sandbox      SandboxReconciler
	Now          func() time.Time
}

// InstalledCapability 表示面向前端与对话工具投影的已安装能力条目。
type InstalledCapability struct {
	Kind              string    `json:"kind"`
	ID                string    `json:"id"`
	SourceType        string    `json:"sourceType"`
	Name              string    `json:"name"`
	DisplayName       string    `json:"displayName"`
	Description       string    `json:"description"`
	Scope             string    `json:"scope"`
	OriginWorkspaceID string    `json:"originWorkspaceId,omitempty"`
	Enabled           bool      `json:"enabled"`
	Status            string    `json:"status"`
	StatusReason      string    `json:"statusReason,omitempty"`
	InstalledAt       time.Time `json:"installedAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// Snapshot 表示当前用户的 SkyBot 完整已安装能力快照及个人云电脑同步状态。
type Snapshot struct {
	Revision   uint64                `json:"revision"`
	SyncStatus string                `json:"syncStatus"`
	SyncError  string                `json:"syncError,omitempty"`
	Items      []InstalledCapability `json:"items"`
}

// SearchMatch 表示对话或管理检索返回的候选能力及本人当前安装状态。
type SearchMatch struct {
	Kind              string `json:"kind"`
	ID                string `json:"id"`
	SourceType        string `json:"sourceType"`
	Name              string `json:"name"`
	DisplayName       string `json:"displayName"`
	Description       string `json:"description"`
	Scope             string `json:"scope"`
	OriginWorkspaceID string `json:"originWorkspaceId,omitempty"`
	Installed         bool   `json:"installed"`
	Enabled           bool   `json:"enabled"`
	Status            string `json:"status"`
	StatusReason      string `json:"statusReason,omitempty"`
}

// InstallRequest 描述一次安装到 SkyBot 的请求。
type InstallRequest struct {
	Kind        string
	ID          string
	WorkspaceID string
	Enabled     *bool
}

// Service 管理用户级 SkyBot Skill / MCP 的安装、启停、卸载、检索与运行时解析。
type Service struct {
	repo         Repository
	assets       AssetReader
	capabilities CapabilityReader
	mcpRuntime   MCPRuntimeResolver
	sandbox      SandboxReconciler
	now          func() time.Time
}

// New 创建 SkyBot 个人能力管理服务。
func New(config Config) (*Service, error) {
	if config.Repository == nil {
		return nil, ErrInvalid
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		repo:         config.Repository,
		assets:       config.Assets,
		capabilities: config.Capabilities,
		mcpRuntime:   config.MCPRuntime,
		sandbox:      config.Sandbox,
		now:          now,
	}, nil
}

// SetSandbox 在启动装配阶段绑定只读对账与非唤醒式同步器。
func (s *Service) SetSandbox(sandbox SandboxReconciler) error {
	if s == nil || sandbox == nil || s.sandbox != nil {
		return ErrInvalid
	}
	s.sandbox = sandbox
	return nil
}

// List 返回本人 SkyBot 已安装能力快照和只读云电脑对账状态，绝不唤醒云电脑。
func (s *Service) List(ctx context.Context, principal identity.Principal, workspaceID string) (Snapshot, error) {
	return s.snapshotWithStatus(ctx, principal, workspaceID, "skybot-list", s.readOnlySyncStatus)
}

// Install 校验目标能力并安装到本人 SkyBot，若云电脑已在线则同步推送。
func (s *Service) Install(ctx context.Context, principal identity.Principal, req InstallRequest) (Snapshot, error) {
	if err := validPrincipal(principal); err != nil {
		return Snapshot{}, err
	}
	kind, id := strings.TrimSpace(req.Kind), strings.TrimSpace(req.ID)
	if !validKind(kind) || id == "" || len(id) > 256 {
		return Snapshot{}, ErrInvalid
	}
	target, err := s.lookupSource(ctx, principal, kind, id, strings.TrimSpace(req.WorkspaceID))
	if err != nil {
		return Snapshot{}, err
	}
	if kind == KindSkill && isReservedSkillName(target.name) {
		return Snapshot{}, ErrReservedSkill
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	now := s.now().UTC()
	if _, err := s.repo.Upsert(ctx, InstalledCapabilityRecord{
		UserID:            principal.SubjectID,
		Kind:              kind,
		CapabilityID:      id,
		SourceType:        target.sourceType,
		OriginWorkspaceID: target.originWorkspaceID,
		Enabled:           enabled,
		InstalledAt:       now,
		UpdatedAt:         now,
	}); err != nil {
		return Snapshot{}, err
	}
	return s.Sync(ctx, principal, req.WorkspaceID)
}

// Toggle 启用或停用已安装在本人 SkyBot 中的能力，并尝试非唤醒同步。
func (s *Service) Toggle(ctx context.Context, principal identity.Principal, kind, id string, enabled bool, workspaceID string) (Snapshot, error) {
	if err := validPrincipal(principal); err != nil {
		return Snapshot{}, err
	}
	kind, id = strings.TrimSpace(kind), strings.TrimSpace(id)
	if !validKind(kind) || id == "" {
		return Snapshot{}, ErrInvalid
	}
	if _, err := s.repo.SetEnabled(ctx, principal.SubjectID, kind, id, enabled, s.now().UTC()); err != nil {
		return Snapshot{}, err
	}
	return s.Sync(ctx, principal, workspaceID)
}

// Uninstall 从本人 SkyBot 移除已安装能力，若云电脑在线则清理对应配置和目录。
func (s *Service) Uninstall(ctx context.Context, principal identity.Principal, kind, id, workspaceID string) (Snapshot, error) {
	if err := validPrincipal(principal); err != nil {
		return Snapshot{}, err
	}
	kind, id = strings.TrimSpace(kind), strings.TrimSpace(id)
	if !validKind(kind) || id == "" {
		return Snapshot{}, ErrInvalid
	}
	if _, _, err := s.repo.Delete(ctx, principal.SubjectID, kind, id, s.now().UTC()); err != nil {
		return Snapshot{}, err
	}
	return s.Sync(ctx, principal, workspaceID)
}

// Sync 将当前安装期望快照推送给已在线的个人云电脑；云电脑未运行则返回 pending_sandbox。
func (s *Service) Sync(ctx context.Context, principal identity.Principal, workspaceID string) (Snapshot, error) {
	return s.snapshotWithStatus(ctx, principal, workspaceID, "skybot-sync", s.syncSandboxIfRunning)
}

func (s *Service) snapshotWithStatus(
	ctx context.Context,
	principal identity.Principal,
	workspaceID string,
	useID string,
	checkFn func(context.Context, identity.Principal, RuntimeResolution) (string, string),
) (Snapshot, error) {
	if err := validPrincipal(principal); err != nil {
		return Snapshot{}, err
	}
	records, revision, err := s.repo.List(ctx, principal.SubjectID)
	if err != nil {
		return Snapshot{}, err
	}
	resolution, err := s.resolveRecords(ctx, principal, workspaceID, useID, records, revision)
	if err != nil {
		return Snapshot{}, err
	}
	syncStatus, syncError := checkFn(ctx, principal, resolution)
	return Snapshot{
		Revision:   revision,
		SyncStatus: syncStatus,
		SyncError:  syncError,
		Items:      resolution.Items,
	}, nil
}

// Search 搜索当前用户可见的可安装 Skill / MCP，并附带本人 SkyBot 的安装和就绪状态。
func (s *Service) Search(ctx context.Context, principal identity.Principal, workspaceID, query, kind string) ([]SearchMatch, error) {
	if err := validPrincipal(principal); err != nil {
		return nil, err
	}
	kind = strings.TrimSpace(kind)
	if kind != "" && !validKind(kind) {
		return nil, ErrInvalid
	}
	snapshot, err := s.List(ctx, principal, workspaceID)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return matchesFromInstalled(snapshot.Items, kind), nil
	}
	candidates, err := s.collectVisibleCandidates(ctx, principal, strings.TrimSpace(workspaceID), kind)
	if err != nil {
		return nil, err
	}
	return filterSearchMatches(candidates, indexInstalledByKey(snapshot.Items), needle), nil
}

func indexInstalledByKey(items []InstalledCapability) map[string]InstalledCapability {
	installedByKey := make(map[string]InstalledCapability, len(items))
	for _, item := range items {
		installedByKey[item.Kind+"\x00"+item.ID] = item
	}
	return installedByKey
}

func filterSearchMatches(candidates []SearchMatch, installedByKey map[string]InstalledCapability, needle string) []SearchMatch {
	var out []SearchMatch
	for _, candidate := range candidates {
		if (candidate.Kind == KindSkill && isReservedSkillName(candidate.Name)) || !matchesQuery(candidate, needle) {
			continue
		}
		if installed, ok := installedByKey[candidate.Kind+"\x00"+candidate.ID]; ok {
			candidate.Installed = true
			candidate.Enabled = installed.Enabled
			candidate.Status = installed.Status
			candidate.StatusReason = installed.StatusReason
		}
		out = append(out, candidate)
	}
	sortSearchMatches(out)
	if len(out) > 25 {
		return out[:25]
	}
	return out
}

func matchesFromInstalled(items []InstalledCapability, kind string) []SearchMatch {
	out := make([]SearchMatch, 0, len(items))
	for _, item := range items {
		if kind != "" && item.Kind != kind {
			continue
		}
		out = append(out, SearchMatch{
			Kind: item.Kind, ID: item.ID, SourceType: item.SourceType,
			Name: item.Name, DisplayName: item.DisplayName, Description: item.Description,
			Scope: item.Scope, OriginWorkspaceID: item.OriginWorkspaceID,
			Installed: true, Enabled: item.Enabled, Status: item.Status, StatusReason: item.StatusReason,
		})
	}
	return out
}

func (s *Service) collectVisibleCandidates(ctx context.Context, principal identity.Principal, workspaceID, kind string) ([]SearchMatch, error) {
	seen := map[string]bool{}
	var out []SearchMatch
	add := func(match SearchMatch) {
		key := match.Kind + "\x00" + match.ID
		if !seen[key] {
			seen[key] = true
			out = append(out, match)
		}
	}
	if s.assets != nil {
		if err := s.collectAssetCandidates(ctx, principal, workspaceID, kind, add); err != nil {
			return nil, err
		}
	}
	if s.capabilities != nil && workspaceID != "" && principal.CanAccessWorkspace(workspaceID) {
		if err := s.collectRegistryCandidates(ctx, principal, workspaceID, kind, add); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) collectAssetCandidates(ctx context.Context, principal identity.Principal, workspaceID, kind string, add func(SearchMatch)) error {
	scopes := visibleAssetScopes(principal, workspaceID)
	for _, scope := range scopes {
		ws := ""
		if scope == assetlibrary.ScopeWorkspace {
			ws = workspaceID
		}
		for _, assetKind := range targetAssetKinds(kind) {
			if err := s.appendAssetsForScopeAndKind(ctx, principal, scope, assetKind, ws, add); err != nil {
				return err
			}
		}
	}
	return nil
}

func visibleAssetScopes(principal identity.Principal, workspaceID string) []assetlibrary.Scope {
	scopes := []assetlibrary.Scope{assetlibrary.ScopePublic}
	if workspaceID != "" && principal.CanAccessWorkspace(workspaceID) {
		scopes = append(scopes, assetlibrary.ScopeWorkspace)
	}
	return scopes
}

func targetAssetKinds(kind string) []assetlibrary.Kind {
	switch kind {
	case KindSkill:
		return []assetlibrary.Kind{assetlibrary.KindSkill}
	case KindMCP:
		return []assetlibrary.Kind{assetlibrary.KindMCP}
	default:
		return []assetlibrary.Kind{assetlibrary.KindSkill, assetlibrary.KindMCP}
	}
}

func (s *Service) appendAssetsForScopeAndKind(
	ctx context.Context,
	principal identity.Principal,
	scope assetlibrary.Scope,
	assetKind assetlibrary.Kind,
	workspaceID string,
	add func(SearchMatch),
) error {
	assets, err := s.assets.List(ctx, principal, assetlibrary.ListRequest{Scope: scope, Kind: assetKind, WorkspaceID: workspaceID})
	if err != nil {
		return err
	}
	for _, asset := range assets {
		if asset.Status != assetlibrary.StatusActive || (asset.LatestVersion == "" && asset.Draft == nil) {
			continue
		}
		add(SearchMatch{
			Kind: string(asset.Kind), ID: asset.ID, SourceType: SourceAsset,
			Name: asset.Name, DisplayName: asset.DisplayName,
			Description: extractAssetDescription(asset),
			Scope:       string(asset.Scope), OriginWorkspaceID: asset.MaintenanceWorkspaceID,
			Status: StatusReady,
		})
	}
	return nil
}

func (s *Service) collectRegistryCandidates(ctx context.Context, principal identity.Principal, workspaceID, kind string, add func(SearchMatch)) error {
	var regKind capabilityregistry.Kind
	switch kind {
	case KindSkill:
		regKind = capabilityregistry.KindSkill
	case KindMCP:
		regKind = capabilityregistry.KindMCP
	}
	caps, err := s.capabilities.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: regKind})
	if err != nil {
		return err
	}
	for _, item := range caps {
		if item.Tags["latest"] == "" && len(item.Releases) == 0 {
			continue
		}
		display := item.DisplayName
		if display == "" {
			display = item.Name
		}
		add(SearchMatch{
			Kind: string(item.Kind), ID: item.ID, SourceType: SourceCapability,
			Name: item.Name, DisplayName: display,
			Scope: string(item.Scope), OriginWorkspaceID: item.WorkspaceID,
			Status: StatusReady,
		})
	}
	return nil
}

func matchesQuery(candidate SearchMatch, needle string) bool {
	haystack := strings.ToLower(strings.Join([]string{candidate.Name, candidate.DisplayName, candidate.Description, candidate.ID}, " "))
	return strings.Contains(haystack, needle)
}

func sortSearchMatches(items []SearchMatch) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Installed != items[j].Installed {
			return items[i].Installed
		}
		return strings.ToLower(items[i].DisplayName) < strings.ToLower(items[j].DisplayName)
	})
}

func extractAssetDescription(asset assetlibrary.Asset) string {
	var raw json.RawMessage
	if asset.Draft != nil && len(asset.Draft.Content) > 0 {
		raw = asset.Draft.Content
	} else if len(asset.Releases) > 0 {
		raw = asset.Releases[len(asset.Releases)-1].Content
	}
	if len(raw) == 0 {
		return ""
	}
	var doc struct {
		Description string `json:"description"`
	}
	_ = json.Unmarshal(raw, &doc)
	return doc.Description
}

func validPrincipal(principal identity.Principal) error {
	if strings.TrimSpace(principal.SubjectID) == "" || principal.IsService() {
		return ErrForbidden
	}
	return nil
}

func validKind(kind string) bool {
	return kind == KindSkill || kind == KindMCP
}

func isReservedSkillName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.HasPrefix(lower, "skymythos-") || strings.HasPrefix(lower, "lark-")
}
