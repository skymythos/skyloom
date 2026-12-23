package assetlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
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
	return sharedScope && (skill.Scope == capabilityregistry.ScopePublic || skill.WorkspaceID == workspaceID) && skill.Kind == capabilityregistry.KindSkill && capabilityregistry.ValidCapabilityID(skill.ID) && !skill.Deleted && !capabilityregistry.IsEmployeeInternalSkill(skill)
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
