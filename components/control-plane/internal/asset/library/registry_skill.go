package assetlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/google/uuid"
)

// RegistrySkillSource 读取 Capability Registry 中的 Skill。*capabilityregistry.Registry 满足这个接口。
type RegistrySkillSource interface {
	List(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)
}

// 注册表 Skill 以只读资产投影到 Marketplace。投影 ID 由注册表能力 ID 派生；
// 版本号与包摘要沿用已发布的注册表 Release。

// SetRegistrySkills 设置能力注册表。设置后 List 和 ResolveCapability 也返回注册表 Skill。
func (s *Service) SetRegistrySkills(source RegistrySkillSource) error {
	if s == nil || source == nil {
		return ErrInvalid
	}
	s.registrySkills = source
	return nil
}

var registryScopes = map[capabilityregistry.Scope]Scope{
	capabilityregistry.ScopePublic:    ScopePublic,
	capabilityregistry.ScopeWorkspace: ScopeWorkspace,
}

// withRegistrySkills 把工作区可见的注册表 Skill 加到列表结尾。没有工作区时不读取能力注册表。
func (s *Service) withRegistrySkills(ctx context.Context, principal identity.Principal, request ListRequest, visible []Asset) ([]Asset, error) {
	if s.registrySkills == nil || request.Kind != "" && request.Kind != KindSkill || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return visible, nil
	}
	skills, err := s.registrySkills.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: request.WorkspaceID, Kind: capabilityregistry.KindSkill})
	if err != nil {
		return nil, err
	}
	for _, skill := range skills {
		if asset, ok := registrySkillAsset(skill, request.WorkspaceID); ok && asset.Scope == request.Scope {
			visible = append(visible, asset)
		}
	}
	return visible, nil
}

func (s *Service) loadAssetOrProjectedSkill(ctx context.Context, principal identity.Principal, assetID string) (Asset, error) {
	trimmedID := strings.TrimSpace(assetID)
	value, err := s.loadAsset(ctx, trimmedID)
	if errors.Is(err, ErrNotFound) {
		return s.getRegistrySkillAsset(ctx, principal, trimmedID)
	}
	return value, err
}

func (s *Service) getRegistrySkillAsset(ctx context.Context, principal identity.Principal, assetID string) (Asset, error) {
	if s.registrySkills == nil || principal.SubjectID == "" {
		return Asset{}, ErrNotFound
	}
	if _, err := uuid.Parse(assetID); err != nil {
		return Asset{}, ErrNotFound
	}
	for _, workspaceID := range registrySkillSearchSpaces(principal) {
		if asset, found := s.findProjectedSkillAssetInSpace(ctx, principal, workspaceID, assetID); found {
			return asset, nil
		}
	}
	return Asset{}, ErrNotFound
}

func (s *Service) findProjectedSkillAssetInSpace(ctx context.Context, principal identity.Principal, workspaceID, assetID string) (Asset, bool) {
	skills, err := s.registrySkills.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: capabilityregistry.KindSkill, IncludeDeprecated: true})
	if err != nil {
		return Asset{}, false
	}
	for _, skill := range skills {
		if automation.RegistrySkillAssetID(skill.ID) != assetID {
			continue
		}
		if asset, ok := registrySkillAsset(skill, workspaceID); ok {
			return asset, true
		}
	}
	return Asset{}, false
}

func registrySkillSearchSpaces(principal identity.Principal) []string {
	raw := make([]string, 0, len(principal.WorkspaceIDs)+len(principal.Memberships)+1)
	raw = append(raw, principal.WorkspaceIDs...)
	for _, membership := range principal.Memberships {
		raw = append(raw, membership.WorkspaceID)
	}
	seen := make(map[string]bool, len(raw)+1)
	spaces := make([]string, 0, len(raw)+1)
	for _, ws := range raw {
		ws = strings.TrimSpace(ws)
		if ws == "" || seen[ws] || !principal.IsPlatformAdmin() && !principal.CanAccessWorkspace(ws) {
			continue
		}
		seen[ws] = true
		spaces = append(spaces, ws)
	}
	if !seen["__public__"] {
		spaces = append(spaces, "__public__")
	}
	return spaces
}

// registrySkillAsset 把注册表记录投影为只读资产。没有可用 Release 时返回 false。
func registrySkillAsset(skill capabilityregistry.Capability, workspaceID string) (Asset, bool) {
	if !registrySkillVisible(skill, workspaceID) {
		return Asset{}, false
	}
	scope := registryScopes[skill.Scope]
	releases := make([]Release, 0, len(skill.Releases))
	for _, release := range skill.Releases {
		if release.YankedAt == nil {
			releases = append(releases, registryRelease(skill, scope, release))
		}
	}
	if len(releases) == 0 {
		return Asset{}, false
	}
	slices.SortStableFunc(releases, func(left, right Release) int { return left.PublishedAt.Compare(right.PublishedAt) })
	newest := releases[len(releases)-1]
	latest := newest.Version
	if tagged := skill.Tags["latest"]; slices.ContainsFunc(releases, func(r Release) bool { return r.Version == tagged }) {
		latest = tagged
	}
	return Asset{
		ID: automation.RegistrySkillAssetID(skill.ID), Kind: KindSkill, Name: skill.Name, DisplayName: registryDisplayName(skill), Scope: scope, Status: StatusActive,
		AuthorUserID: skill.OwnerUserID, OriginWorkspaceID: skill.WorkspaceID, MaintenanceWorkspaceID: skill.WorkspaceID, MaintainerUserIDs: []string{},
		Releases: releases, LatestVersion: latest, CreatedAt: releases[0].PublishedAt, UpdatedAt: newest.PublishedAt, RegistryCapabilityID: skill.ID,
	}, true
}

func registryRelease(skill capabilityregistry.Capability, scope Scope, release capabilityregistry.Release) Release {
	content, _ := json.Marshal(PackageContent{Digest: release.SHA256, Size: release.Size, Name: skill.Name, Version: release.Version})
	return Release{
		ID: automation.RegistrySkillReleaseID(skill.ID, release.Version), AssetID: automation.RegistrySkillAssetID(skill.ID), Version: release.Version, Scope: scope,
		WorkspaceID: skill.WorkspaceID, Content: content, Digest: release.SHA256, PublishedBy: skill.OwnerUserID, PublishedAt: release.PublishedAt.UTC(),
	}
}

func registryDisplayName(skill capabilityregistry.Capability) string {
	if skill.DisplayName != "" {
		return skill.DisplayName
	}
	return skill.Name
}

// resolveRegistrySkill 在工作区可见的注册表 Skill 中查找别名 ID。注册表只返回可见的记录，所以找不到时返回 ErrNotFound。
func (s *Service) resolveRegistrySkill(ctx context.Context, principal identity.Principal, workspaceID string, ref automation.CapabilityRef) (ResolvedCapability, error) {
	if s.registrySkills == nil {
		return ResolvedCapability{}, ErrNotFound
	}
	skills, err := s.registrySkills.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: capabilityregistry.KindSkill, IncludeDeprecated: true})
	if errors.Is(err, capabilityregistry.ErrForbidden) {
		return ResolvedCapability{}, ErrForbidden
	}
	if err != nil {
		return ResolvedCapability{}, err
	}
	for _, skill := range skills {
		if registrySkillVisible(skill, workspaceID) && automation.RegistrySkillAssetID(skill.ID) == ref.AssetID {
			return registryResolved(skill, ref)
		}
	}
	return ResolvedCapability{}, ErrNotFound
}

func registrySkillVisible(skill capabilityregistry.Capability, workspaceID string) bool {
	_, sharedScope := registryScopes[skill.Scope]
	inWorkspace := skill.Scope == capabilityregistry.ScopePublic || workspaceID != "__public__" && skill.WorkspaceID == workspaceID
	return sharedScope && inWorkspace && skill.Kind == capabilityregistry.KindSkill && capabilityregistry.ValidCapabilityID(skill.ID) && !skill.Deleted && !capabilityregistry.IsEmployeeInternalSkill(skill)
}

func isHiddenInternalSkillAsset(asset Asset) bool {
	return asset.Kind == KindSkill && capabilityregistry.IsEmployeeInternalSkillName(asset.Name)
}

func registryResolved(skill capabilityregistry.Capability, ref automation.CapabilityRef) (ResolvedCapability, error) {
	for _, release := range skill.Releases {
		if release.Version == ref.Version && release.YankedAt == nil && validDigest(release.SHA256) {
			return ResolvedCapability{Ref: ref, Name: skill.Name, Digest: release.SHA256, Deprecated: release.DeprecatedAt != nil}, nil
		}
	}
	return ResolvedCapability{}, ErrNotFound
}

func (s *Service) ResolveLegacySkillRef(ctx context.Context, principal identity.Principal, workspaceID, raw string) (ResolvedCapability, error) {
	target := strings.TrimSpace(raw)
	if principal.SubjectID == "" || workspaceID == "" || target == "" {
		return ResolvedCapability{}, ErrInvalid
	}
	if !principal.CanAccessWorkspace(workspaceID) {
		return ResolvedCapability{}, ErrForbidden
	}
	targetName := normalizeLegacySkillTarget(target)
	for _, scope := range []Scope{ScopeWorkspace, ScopePublic} {
		resolved, found, err := s.resolveLegacySkillInScope(ctx, principal, workspaceID, scope, target, targetName)
		if err != nil || found {
			return resolved, err
		}
	}
	return ResolvedCapability{}, ErrNotFound
}

func normalizeLegacySkillTarget(target string) string {
	targetName := target
	if at := strings.LastIndex(targetName, "@"); at > 0 && !strings.Contains(targetName, ":") {
		targetName = targetName[:at]
	}
	return strings.TrimPrefix(targetName, "skill/")
}

func (s *Service) resolveLegacySkillInScope(ctx context.Context, principal identity.Principal, workspaceID string, scope Scope, target, targetName string) (ResolvedCapability, bool, error) {
	items, err := s.List(ctx, principal, ListRequest{Scope: scope, Kind: KindSkill, WorkspaceID: workspaceID})
	if err != nil {
		return ResolvedCapability{}, false, err
	}
	for _, item := range items {
		if !matchesLegacySkillItem(item, target, targetName) {
			continue
		}
		ref := automation.CapabilityRef{Kind: automation.CapabilitySkill, AssetID: item.ID, Version: item.LatestVersion}
		resolved, resolveErr := s.ResolveCapability(ctx, principal, workspaceID, ref)
		return resolved, true, resolveErr
	}
	return ResolvedCapability{}, false, nil
}

func matchesLegacySkillItem(item Asset, target, targetName string) bool {
	if item.Status != StatusActive || item.LatestVersion == "" {
		return false
	}
	return item.Name == targetName || item.ID == target || item.RegistryCapabilityID == target
}
