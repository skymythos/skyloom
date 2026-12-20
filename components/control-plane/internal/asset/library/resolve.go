package assetlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	gatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// RemoteMCP 是 MCP 资产发布内容中的远程服务定义，来自内容的 mcpServers（只有一个服务）。
// Headers 是没有渲染的模板，例如 "Bearer {{artifact.TOKEN}}"；派发时用环境凭据渲染。
type RemoteMCP struct {
	Source gatewayapi.Source
	// Name 是 mcpServers 中的服务名。
	Name    string
	URL     string
	Headers map[string]string
}

// ResolvedCapability 是步骤或环境引用的一个能力版本。
type ResolvedCapability struct {
	Ref automation.CapabilityRef
	// Name 是资产名称，满足 [a-z][a-z0-9-]*。Skill 用它作为安装目录名。
	Name string
	// Digest 是 64 位小写十六进制的发布摘要。Skill 和 CLI 是包 ZIP 的 SHA-256。
	Digest string
	// Deprecated 表示注册表中此精确版本已弃用。
	Deprecated bool
	// Platform 只用于 CLI：any 或 GOOS/GOARCH。
	Platform string
	// MCP 只用于 mcp 类型。
	MCP *RemoteMCP
}

var capabilityKinds = map[string]Kind{automation.CapabilitySkill: KindSkill, automation.CapabilityCLI: KindCLI, automation.CapabilityMCP: KindMCP}

// ResolveCapability 返回工作区可以使用的一个能力版本。
// 资产或版本不存在、已删除或已下架时返回 ErrNotFound；版本对工作区不可见时返回 ErrForbidden。
// 可见规则与 Marketplace 范围一致：公开 Release、维护工作区自己的 Release。
// 注册表 Skill 按 RegistrySkillAssetID 生成的精确投影 ID 解析。
func (s *Service) ResolveCapability(ctx context.Context, principal identity.Principal, workspaceID string, ref automation.CapabilityRef) (ResolvedCapability, error) {
	kind, known := capabilityKinds[ref.Kind]
	if principal.SubjectID == "" || workspaceID == "" || !known {
		return ResolvedCapability{}, ErrInvalid
	}
	if !principal.CanAccessWorkspace(workspaceID) {
		return ResolvedCapability{}, ErrForbidden
	}
	value, err := s.loadAsset(ctx, ref.AssetID)
	if errors.Is(err, ErrNotFound) && kind == KindSkill {
		return s.resolveRegistrySkill(ctx, principal, workspaceID, ref)
	}
	if err != nil {
		return ResolvedCapability{}, err
	}
	if value.Builtin {
		if err := s.AuthorizeBuiltinAsset(ctx, value.ID); err != nil {
			return ResolvedCapability{}, err
		}
	}
	release, err := workspaceRelease(workspaceID, value, kind, ref.Version)
	if err != nil {
		return ResolvedCapability{}, err
	}
	return resolvedRelease(value, release, ref)
}

// workspaceRelease 查找资产的一个版本，并检查它对工作区可见。
func workspaceRelease(workspaceID string, value Asset, kind Kind, version string) (Release, error) {
	if value.Kind != kind || value.Status != StatusActive {
		return Release{}, ErrNotFound
	}
	if version == "current" {
		version = value.LatestVersion
	}
	index := slices.IndexFunc(value.Releases, func(release Release) bool { return release.Version == version })
	if index < 0 {
		return Release{}, ErrNotFound
	}
	if !value.ReleaseVisibleInWorkspace(workspaceID, value.Releases[index]) {
		return Release{}, ErrForbidden
	}
	return value.Releases[index], nil
}

// ReleaseVisibleInWorkspace 验证已读取的资产快照是否可在当前工作区使用。
func (value Asset) ReleaseVisibleInWorkspace(workspaceID string, release Release) bool {
	if !value.Scope.Valid() || !release.Scope.Valid() {
		return false
	}
	if value.Scope == ScopePublic {
		return release.Scope == ScopePublic || value.MaintenanceWorkspaceID == workspaceID
	}
	return value.MaintenanceWorkspaceID == workspaceID
}

func resolvedRelease(value Asset, release Release, ref automation.CapabilityRef) (ResolvedCapability, error) {
	resolved := ResolvedCapability{Ref: ref, Name: value.Name, Digest: release.Digest}
	if value.Kind == KindMCP {
		remote, err := ParseRemoteMCP(release.Content)
		resolved.MCP = &remote
		return resolved, err
	}
	content, err := ParsePackageContent(release.Content)
	if err != nil || content.Digest != release.Digest || !validDigest(release.Digest) {
		return ResolvedCapability{}, ErrInvalid
	}
	resolved.Platform = content.Platform
	return resolved, nil
}

// ParseRemoteMCP 读取 MCP 资产内容中的唯一服务。它不检查地址策略：发布时已经检查，派发时再按当前策略检查。
func ParseRemoteMCP(raw json.RawMessage) (RemoteMCP, error) {
	var value mcpContent
	if err := json.Unmarshal(raw, &value); err != nil || len(value.MCPServers) != 1 {
		return RemoteMCP{}, ErrInvalid
	}
	for name, server := range value.MCPServers {
		return RemoteMCP{Name: name, URL: server.URL, Headers: maps.Clone(server.Headers), Source: server}, nil
	}
	return RemoteMCP{}, ErrInvalid
}
