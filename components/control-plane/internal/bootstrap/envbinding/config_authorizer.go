package envbinding

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	artifacttemplate "github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifacttemplate"
)

type EnvironmentAgentReader interface {
	Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error)
}
type EnvironmentCapabilityReader interface {
	GetManaged(context.Context, identity.Principal, capabilityregistry.Scope, string, capabilityregistry.Kind, string) (capabilityregistry.Capability, error)
	List(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)
}

type MarketplaceMCPTemplateSource struct{ Assets EnvironmentAgentReader }

func (s MarketplaceMCPTemplateSource) assetRelease(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef, version string) (assetlibrary.Asset, assetlibrary.Release, error) {
	if s.Assets == nil || ref.Kind != environmentconfig.ArtifactMCP || ref.ID == "" || version == "" {
		return assetlibrary.Asset{}, assetlibrary.Release{}, environmentconfig.ErrInvalid
	}
	reader := s.Assets.Get
	if runtime, ok := s.Assets.(interface {
		GetForExecution(context.Context, identity.Principal, string) (assetlibrary.Asset, error)
	}); ok {
		reader = runtime.GetForExecution
	}
	value, err := reader(ctx, p, ref.ID)
	if err != nil {
		return assetlibrary.Asset{}, assetlibrary.Release{}, mapAssetReadError(err)
	}
	release, err := findMCPAssetRelease(value, version)
	if err != nil {
		return assetlibrary.Asset{}, assetlibrary.Release{}, err
	}
	return value, release, nil
}

func mapAssetReadError(err error) error {
	if errors.Is(err, assetlibrary.ErrNotFound) {
		return environmentconfig.ErrNotFound
	}
	if errors.Is(err, assetlibrary.ErrForbidden) {
		return environmentconfig.ErrForbidden
	}
	return err
}

func findMCPAssetRelease(value assetlibrary.Asset, version string) (assetlibrary.Release, error) {
	if value.Status != assetlibrary.StatusActive || value.Kind != assetlibrary.KindMCP {
		return assetlibrary.Release{}, environmentconfig.ErrNotFound
	}
	if version == "current" {
		version = value.LatestVersion
	}
	for _, release := range value.Releases {
		if release.Version == version {
			return release, nil
		}
	}
	return assetlibrary.Release{}, environmentconfig.ErrNotFound
}
func (s MarketplaceMCPTemplateSource) GetMCPTemplate(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef) (environmentconfig.Template, error) {
	value, release, err := s.assetRelease(ctx, p, ref, ref.Version)
	if err != nil {
		return environmentconfig.Template{}, err
	}
	keys, err := assetlibrary.MCPArtifactKeys(release.Content)
	if err != nil {
		return environmentconfig.Template{}, environmentconfig.ErrInvalid
	}
	return environmentconfig.Template{Artifact: ref, Content: release.Content, OwnKeys: keys, PlatformKeys: mcpEnvironmentKeys(release.Content), Revision: max(uint64(1), value.Revision), UpdatedBy: release.PublishedBy, UpdatedAt: release.PublishedAt}, nil
}
func (s MarketplaceMCPTemplateSource) GetMCPRelease(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef, version string) (environmentconfig.Release, error) {
	_, release, err := s.assetRelease(ctx, p, ref, version)
	if err != nil {
		return environmentconfig.Release{}, err
	}
	if ref.Version != "current" && version != ref.Version {
		return environmentconfig.Release{}, environmentconfig.ErrNotFound
	}
	return marketplaceMCPProfileRelease(ref, release)
}
func (s MarketplaceMCPTemplateSource) ListMCPReleases(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef) ([]environmentconfig.Release, error) {
	_, release, err := s.assetRelease(ctx, p, ref, ref.Version)
	if err != nil {
		return nil, err
	}
	value, err := marketplaceMCPProfileRelease(ref, release)
	if err != nil {
		return nil, err
	}
	return []environmentconfig.Release{value}, nil
}

func marketplaceMCPProfileRelease(ref environmentconfig.ArtifactRef, release assetlibrary.Release) (environmentconfig.Release, error) {
	keys, err := assetlibrary.MCPArtifactKeys(release.Content)
	if err != nil {
		return environmentconfig.Release{}, environmentconfig.ErrInvalid
	}
	environmentKeys := mcpEnvironmentKeys(release.Content)
	return environmentconfig.Release{
		Artifact: ref, Version: release.Version, Content: release.Content, OwnKeys: keys, PlatformKeys: environmentKeys,
		Digest: release.Digest, PublishedBy: release.PublishedBy, PublishedAt: release.PublishedAt,
	}, nil
}

// ArtifactAuthorizer 按资产维护权限授权配置值与使用快照，公开目录可见性不授予私有配置读取权。
type ArtifactAuthorizer struct {
	Agents       EnvironmentAgentReader
	Capabilities EnvironmentCapabilityReader
}

func (a ArtifactAuthorizer) AuthorizeArtifact(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef, action environmentconfig.Action) error {
	if p.SubjectID == "" || !validArtifactAction(action) {
		return environmentconfig.ErrForbidden
	}
	if ref.Kind == environmentconfig.ArtifactAgent || ref.Kind == environmentconfig.ArtifactMCP || ref.Kind == environmentconfig.ArtifactSkill {
		handled, err := a.authorizeAssetArtifact(ctx, p, ref, action)
		if handled {
			return err
		}
		if ref.Kind == environmentconfig.ArtifactAgent {
			return environmentconfig.ErrForbidden
		}
	}
	return a.authorizeCapabilityArtifact(ctx, p, ref, action)
}

func validArtifactAction(action environmentconfig.Action) bool {
	return action == environmentconfig.ActionRead ||
		action == environmentconfig.ActionManage ||
		action == environmentconfig.ActionConfigure ||
		action == environmentconfig.ActionUse
}

func (a ArtifactAuthorizer) authorizeAssetArtifact(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef, action environmentconfig.Action) (bool, error) {
	if a.Agents == nil {
		return ref.Kind == environmentconfig.ArtifactAgent, environmentconfig.ErrForbidden
	}
	asset, ok := a.lookupMatchedAsset(ctx, p, ref)
	if !ok {
		return false, nil
	}
	if requiresAssetMaintenance(ref.Kind, action) && !canMaintainEnvironmentAgent(p, asset) {
		return true, environmentconfig.ErrForbidden
	}
	if ref.Version == "draft" {
		return true, authorizeAssetDraft(asset, action)
	}
	return true, authorizeEnvironmentAssetRelease(asset, ref)
}

func (a ArtifactAuthorizer) lookupMatchedAsset(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef) (assetlibrary.Asset, bool) {
	asset, err := a.Agents.Get(ctx, p, ref.ID)
	if err != nil || asset.ID != ref.ID || asset.Kind != assetlibrary.Kind(ref.Kind) || asset.RegistryCapabilityID != "" {
		return assetlibrary.Asset{}, false
	}
	return asset, true
}

func requiresAssetMaintenance(kind environmentconfig.ArtifactKind, action environmentconfig.Action) bool {
	return (kind == environmentconfig.ArtifactAgent && action != environmentconfig.ActionRead) || action == environmentconfig.ActionManage
}

func authorizeAssetDraft(asset assetlibrary.Asset, action environmentconfig.Action) error {
	if action == environmentconfig.ActionUse || action == environmentconfig.ActionConfigure || (action == environmentconfig.ActionRead && asset.Draft == nil) {
		return environmentconfig.ErrInvalid
	}
	return nil
}

func (a ArtifactAuthorizer) authorizeCapabilityArtifact(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef, action environmentconfig.Action) error {
	if a.Capabilities == nil || (ref.Kind != environmentconfig.ArtifactMCP && ref.Kind != environmentconfig.ArtifactSkill) {
		return environmentconfig.ErrForbidden
	}
	if ref.Kind == environmentconfig.ArtifactSkill && !strings.Contains(ref.ID, ":") {
		return a.authorizeProjectedRegistrySkill(ctx, p, ref, action)
	}
	// Capability ID 的字段只是定位符；GetManaged/List 仍执行真实的领域授权。
	parts := strings.Split(ref.ID, ":")
	if len(parts) != 4 || parts[2] != string(ref.Kind) {
		return environmentconfig.ErrInvalid
	}
	scope, workspace, kind, name := capabilityregistry.Scope(parts[0]), parts[1], capabilityregistry.Kind(parts[2]), parts[3]
	value, ok := a.lookupCapability(ctx, p, ref.ID, scope, workspace, kind, name, action)
	if !ok || value.ID != ref.ID || value.Kind != kind {
		return environmentconfig.ErrForbidden
	}
	return authorizeCapabilityRelease(value, ref, action)
}

func (a ArtifactAuthorizer) authorizeProjectedRegistrySkill(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef, action environmentconfig.Action) error {
	if _, err := automation.ParseCapabilityRef(automation.CapabilitySkill + "/" + ref.ID + "@1.0.0"); err != nil {
		return environmentconfig.ErrInvalid
	}
	value, ok := a.lookupProjectedRegistrySkill(ctx, p, ref.ID, ref.WorkspaceID)
	if !ok {
		return environmentconfig.ErrForbidden
	}
	if action == environmentconfig.ActionManage && !a.canManageCapability(ctx, p, value) {
		return environmentconfig.ErrForbidden
	}
	return authorizeProjectedSkillVersion(value, ref.Version, action)
}

func (a ArtifactAuthorizer) canManageCapability(ctx context.Context, p identity.Principal, value capabilityregistry.Capability) bool {
	_, err := a.Capabilities.GetManaged(ctx, p, value.Scope, value.WorkspaceID, value.Kind, value.Name)
	return err == nil
}

func authorizeProjectedSkillVersion(value capabilityregistry.Capability, version string, action environmentconfig.Action) error {
	if version == "draft" {
		return authorizeProjectedSkillDraft(value, action)
	}
	for _, release := range value.Releases {
		if matchesProjectedSkillRelease(release, version, action) {
			return nil
		}
	}
	return environmentconfig.ErrNotFound
}

func authorizeProjectedSkillDraft(value capabilityregistry.Capability, action environmentconfig.Action) error {
	switch action {
	case environmentconfig.ActionUse, environmentconfig.ActionConfigure:
		return environmentconfig.ErrInvalid
	case environmentconfig.ActionRead:
		if value.Draft == nil {
			return environmentconfig.ErrInvalid
		}
	case environmentconfig.ActionManage:
		return nil
	}
	return nil
}

func matchesProjectedSkillRelease(release capabilityregistry.Release, version string, action environmentconfig.Action) bool {
	if release.Version != version || release.YankedAt != nil {
		return false
	}
	return action != environmentconfig.ActionManage || release.DeprecatedAt == nil
}

func (a ArtifactAuthorizer) lookupProjectedRegistrySkill(ctx context.Context, p identity.Principal, projectedID, workspaceID string) (capabilityregistry.Capability, bool) {
	spaces, ok := projectedSkillSearchSpaces(p, workspaceID)
	if !ok {
		return capabilityregistry.Capability{}, false
	}
	for _, ws := range spaces {
		if candidate, found := a.findProjectedSkillInWorkspace(ctx, p, ws, projectedID); found {
			return candidate, true
		}
	}
	return capabilityregistry.Capability{}, false
}

func projectedSkillSearchSpaces(p identity.Principal, workspaceID string) ([]string, bool) {
	if workspaceID != "" {
		if !p.CanAccessWorkspace(workspaceID) {
			return nil, false
		}
		return []string{workspaceID}, true
	}
	raw := append(append([]string(nil), p.WorkspaceIDs...), memberWorkspaceIDs(p)...)
	raw = append(raw, "__public__")
	seen := make(map[string]bool, len(raw))
	spaces := make([]string, 0, len(raw))
	for _, ws := range raw {
		if ws != "" && !seen[ws] {
			seen[ws] = true
			spaces = append(spaces, ws)
		}
	}
	return spaces, true
}

func (a ArtifactAuthorizer) findProjectedSkillInWorkspace(ctx context.Context, p identity.Principal, ws, projectedID string) (capabilityregistry.Capability, bool) {
	list, err := a.Capabilities.List(ctx, p, capabilityregistry.ListRequest{WorkspaceID: ws, Kind: capabilityregistry.KindSkill, IncludeDeprecated: true})
	if err != nil {
		return capabilityregistry.Capability{}, false
	}
	for _, candidate := range list {
		if matchesProjectedRegistrySkill(candidate, ws, projectedID) {
			return candidate, true
		}
	}
	return capabilityregistry.Capability{}, false
}

func matchesProjectedRegistrySkill(candidate capabilityregistry.Capability, ws, projectedID string) bool {
	inScope := candidate.Scope == capabilityregistry.ScopePublic || ws != "__public__" && candidate.WorkspaceID == ws
	if !inScope || candidate.Kind != capabilityregistry.KindSkill || candidate.Deleted {
		return false
	}
	if !capabilityregistry.ValidCapabilityID(candidate.ID) || capabilityregistry.IsEmployeeInternalSkill(candidate) {
		return false
	}
	return automation.RegistrySkillAssetID(candidate.ID) == projectedID
}

func authorizeCapabilityRelease(value capabilityregistry.Capability, ref environmentconfig.ArtifactRef, action environmentconfig.Action) error {
	if ref.Version == "draft" {
		if action == environmentconfig.ActionUse || (action == environmentconfig.ActionRead && value.Draft == nil) {
			return environmentconfig.ErrInvalid
		}
		return nil
	}
	for _, release := range value.Releases {
		if release.Version == ref.Version && release.YankedAt == nil && release.DeprecatedAt == nil {
			return nil
		}
	}
	return environmentconfig.ErrNotFound
}

func (a ArtifactAuthorizer) lookupCapability(ctx context.Context, p identity.Principal, refID string, scope capabilityregistry.Scope, workspace string, kind capabilityregistry.Kind, name string, action environmentconfig.Action) (capabilityregistry.Capability, bool) {
	if managed, err := a.Capabilities.GetManaged(ctx, p, scope, workspace, kind, name); err == nil {
		return managed, true
	}
	if action != environmentconfig.ActionRead {
		return capabilityregistry.Capability{}, false
	}
	spaces := append(append([]string(nil), p.WorkspaceIDs...), memberWorkspaceIDs(p)...)
	for _, id := range spaces {
		list, listErr := a.Capabilities.List(ctx, p, capabilityregistry.ListRequest{WorkspaceID: id, Kind: kind})
		if listErr != nil {
			continue
		}
		for _, candidate := range list {
			if candidate.ID == refID {
				return candidate, true
			}
		}
	}
	return capabilityregistry.Capability{}, false
}

func memberWorkspaceIDs(p identity.Principal) []string {
	out := make([]string, 0, len(p.Memberships))
	for _, member := range p.Memberships {
		out = append(out, member.WorkspaceID)
	}
	return out
}
func authorizeEnvironmentAssetRelease(asset assetlibrary.Asset, ref environmentconfig.ArtifactRef) error {
	version := ref.Version
	if version == "current" {
		version = asset.LatestVersion
	}
	for _, release := range asset.Releases {
		if release.Version == version {
			if ref.Kind == environmentconfig.ArtifactMCP && ref.WorkspaceID != "" && !asset.ReleaseVisibleInWorkspace(ref.WorkspaceID, release) {
				return environmentconfig.ErrForbidden
			}
			return nil
		}
	}
	return environmentconfig.ErrNotFound
}

func canMaintainEnvironmentAgent(p identity.Principal, a assetlibrary.Asset) bool {
	return !a.Builtin && p.CanWriteWorkspace(a.MaintenanceWorkspaceID)
}

func mcpEnvironmentKeys(content json.RawMessage) []string {
	refs, err := artifacttemplate.BindingReferencesJSON(content)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, ref := range refs {
		if key, ok := strings.CutPrefix(ref, "env."); ok {
			out = append(out, key)
		}
	}
	return out
}
