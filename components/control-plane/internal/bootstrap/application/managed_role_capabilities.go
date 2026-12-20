package application

import (
	"context"
	"errors"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"slices"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"gopkg.in/yaml.v3"
)

type managedCapabilityRegistry interface {
	List(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)
	Resolve(context.Context, identity.Principal, capabilityregistry.ResolveRequest) (capabilityregistry.ResolveResult, error)
}

type managedRoleCapabilities struct {
	registry managedCapabilityRegistry
	assets   appenv.CapabilityCatalog
}

// ErrManagedRoleLocalMCPUnsupported 区分镜像侧车 MCP 与缺失版本，
// 提示调用方改用本地命令或远程 MCP。
var ErrManagedRoleLocalMCPUnsupported = errors.New("托管角色暂不支持镜像侧车 MCP；请选择本地命令或 Remote MCP")
var ErrManagedRoleMCPAuthenticationUnsupported = errors.New("平台托管角色暂不支持需要连接器或凭据头的 MCP")

func (validator managedRoleCapabilities) ValidateManagedRoleCapabilities(ctx context.Context, principal identity.Principal, workspaceID string, refs []assetlibrary.ManagedCapabilityReference) error {
	return validator.validateCapabilities(ctx, principal, workspaceID, refs, false)
}

func (validator managedRoleCapabilities) validateCapabilities(ctx context.Context, principal identity.Principal, workspaceID string, refs []assetlibrary.ManagedCapabilityReference, rejectDeprecated bool) error {
	if principal.SubjectID == "" || workspaceID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return assetlibrary.ErrForbidden
	}
	if len(refs) == 0 {
		return nil
	}
	if err := validator.validateManagedAssetReferences(ctx, principal, workspaceID, refs, rejectDeprecated); err != nil {
		return err
	}
	return validator.validateRegistryCapabilities(ctx, principal, workspaceID, registryCapabilityReferences(refs), rejectDeprecated)
}

func registryCapabilityReferences(refs []assetlibrary.ManagedCapabilityReference) []assetlibrary.ManagedCapabilityReference {
	legacy := make([]assetlibrary.ManagedCapabilityReference, 0, len(refs))
	for _, ref := range refs {
		if ref.AssetID == "" {
			legacy = append(legacy, ref)
		}
	}
	return legacy
}

func (validator managedRoleCapabilities) validateRegistryCapabilities(ctx context.Context, principal identity.Principal, workspaceID string, refs []assetlibrary.ManagedCapabilityReference, rejectDeprecated bool) error {
	if len(refs) == 0 {
		return nil
	}
	if validator.registry == nil {
		return assetlibrary.ErrInvalid
	}
	request := capabilityregistry.ResolveRequest{WorkspaceID: workspaceID}
	for _, ref := range refs {
		request.References = append(request.References, capabilityregistry.CapabilityReference{Kind: capabilityregistry.Kind(ref.Kind), Name: ref.Name, Version: ref.Version, Required: true})
	}
	resolved, err := validator.registry.Resolve(ctx, principal, request)
	if err != nil {
		return errors.Join(assetlibrary.ErrInvalid, err)
	}
	if len(resolved.Locks) != len(refs) || rejectDeprecated && len(resolved.Warnings) > 0 {
		return assetlibrary.ErrInvalid
	}
	mcpCapabilities, err := validator.registryMCPDefinitions(ctx, principal, workspaceID, resolved.Locks)
	if err != nil {
		return err
	}
	return validateRegistryCapabilityLocks(refs, resolved.Locks, mcpCapabilities)
}

func (validator managedRoleCapabilities) registryMCPDefinitions(ctx context.Context, principal identity.Principal, workspaceID string, locks []capabilityregistry.CapabilityLock) ([]capabilityregistry.Capability, error) {
	if !slices.ContainsFunc(locks, func(lock capabilityregistry.CapabilityLock) bool { return lock.Kind == capabilityregistry.KindMCP }) {
		return nil, nil
	}
	capabilities, err := validator.registry.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: capabilityregistry.KindMCP})
	if err != nil {
		return nil, errors.Join(assetlibrary.ErrInvalid, err)
	}
	return capabilities, nil
}

func validateRegistryCapabilityLocks(refs []assetlibrary.ManagedCapabilityReference, locks []capabilityregistry.CapabilityLock, mcpCapabilities []capabilityregistry.Capability) error {
	for index, ref := range refs {
		lock := locks[index]
		if string(lock.Kind) != ref.Kind || lock.Name != ref.Name || lock.Version != ref.Version || strings.TrimPrefix(lock.SHA256, "sha256:") != strings.TrimPrefix(ref.Digest, "sha256:") {
			return assetlibrary.ErrInvalid
		}
		if lock.Kind == capabilityregistry.KindMCP {
			if err := validateManagedRoleMCP(lock, mcpCapabilities); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateManagedRoleMCP(lock capabilityregistry.CapabilityLock, capabilities []capabilityregistry.Capability) error {
	for _, capability := range capabilities {
		if capability.Kind != capabilityregistry.KindMCP || capability.Name != lock.Name || capability.Scope != lock.Scope || capability.WorkspaceID != lock.WorkspaceID {
			continue
		}
		for _, release := range capability.Releases {
			if release.Version != lock.Version || release.SHA256 != lock.SHA256 || release.ManifestSHA != lock.ManifestSHA256 {
				continue
			}
			var manifest struct {
				Spec struct {
					Type              string            `yaml:"type"`
					ConnectorSlots    []string          `yaml:"connectorSlots"`
					CredentialHeaders map[string]string `yaml:"credentialHeaders"`
				} `yaml:"spec"`
			}
			if yaml.Unmarshal([]byte(release.Manifest.Raw), &manifest) != nil {
				return assetlibrary.ErrInvalid
			}
			if strings.EqualFold(strings.TrimSpace(manifest.Spec.Type), "local") {
				return errors.Join(assetlibrary.ErrInvalid, ErrManagedRoleLocalMCPUnsupported)
			}
			if strings.EqualFold(strings.TrimSpace(manifest.Spec.Type), "remote") {
				return nil
			}
			return assetlibrary.ErrInvalid
		}
	}
	return assetlibrary.ErrInvalid
}

// RequiresConnector 读取精确发布的 MCP 元数据，公有 Remote MCP 不需要个人连接。
func (v managedRoleCapabilities) RequiresConnector(ctx context.Context, p identity.Principal, ws string, refs []assetlibrary.ManagedCapabilityReference) (bool, error) {
	if err := v.ValidateManagedRoleCapabilities(ctx, p, ws, refs); err != nil {
		return false, err
	}
	legacy := make([]assetlibrary.ManagedCapabilityReference, 0, len(refs))
	for _, ref := range refs {
		if ref.AssetID == "" {
			legacy = append(legacy, ref)
		}
	}
	// 新资产的个人模板参数由 ResolveRuntime 核验，不要求旧自定义连接器。
	needs := false
	if len(legacy) == 0 {
		return needs, nil
	}
	if err := v.ValidateManagedRoleCapabilities(ctx, p, ws, legacy); err != nil {
		return false, err
	}
	if v.registry == nil {
		return needs, nil
	}
	capabilities, err := v.registry.List(ctx, p, capabilityregistry.ListRequest{WorkspaceID: ws, Kind: capabilityregistry.KindMCP})
	if err != nil {
		return false, err
	}
	for _, ref := range legacy {
		if ref.Kind != "mcp" {
			continue
		}
		found := false
		for _, c := range capabilities {
			if c.Name != ref.Name {
				continue
			}
			for _, release := range c.Releases {
				if release.Version != ref.Version || strings.TrimPrefix(release.SHA256, "sha256:") != strings.TrimPrefix(ref.Digest, "sha256:") {
					continue
				}
				var manifest struct {
					Spec struct {
						ConnectorSlots    []string          `yaml:"connectorSlots"`
						CredentialHeaders map[string]string `yaml:"credentialHeaders"`
					} `yaml:"spec"`
				}
				if yaml.Unmarshal([]byte(release.Manifest.Raw), &manifest) != nil {
					return false, assetlibrary.ErrInvalid
				}
				found = true
				needs = needs || len(manifest.Spec.ConnectorSlots) > 0 || len(manifest.Spec.CredentialHeaders) > 0
			}
		}
		if !found {
			return false, assetlibrary.ErrInvalid
		}
	}
	return needs, nil
}
