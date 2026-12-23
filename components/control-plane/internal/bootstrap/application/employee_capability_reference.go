package application

import (
	"context"
	"errors"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// managedReferenceCandidate 用当前 Principal 重新验证一个精确引用，并投影目录展示
// 字段。授权、不存在、无效和下架引用返回 false；可识别的依赖读取失败向上传播。
func (catalog employeeCapabilityCatalog) managedReferenceCandidate(ctx context.Context, principal identity.Principal, workspaceID string, ref assetlibrary.ManagedCapabilityReference) (workspaceagent.EmployeeCapabilityCandidate, bool, error) {
	ref, ok := normalizedManagedCapabilityRef(ref)
	if !ok {
		return workspaceagent.EmployeeCapabilityCandidate{}, false, nil
	}
	if err := catalog.validator.ValidateManagedRoleCapabilities(ctx, principal, workspaceID, []assetlibrary.ManagedCapabilityReference{ref}); err != nil {
		if employeeCapabilityRejected(err) {
			return workspaceagent.EmployeeCapabilityCandidate{}, false, nil
		}
		return workspaceagent.EmployeeCapabilityCandidate{}, false, mapEmployeeCapabilityQueryError(err)
	}
	if ref.AssetID == "" {
		deprecated, err := catalog.legacyReferenceDeprecated(ctx, principal, workspaceID, ref)
		if err != nil {
			return workspaceagent.EmployeeCapabilityCandidate{}, false, err
		}
		if deprecated {
			return workspaceagent.EmployeeCapabilityCandidate{}, false, nil
		}
		return catalog.legacyReferenceCandidate(ctx, principal, workspaceID, ref), true, nil
	}
	return catalog.assetReferenceCandidate(ctx, principal, workspaceID, ref)
}

// employeeCapabilityRejected 只把授权、不存在、无效和已下架视为不可选取；
// 其他读取失败必须向上传播，不能伪装成“目录无匹配”。共享 validator 已折叠
// 的部分仍按 ErrInvalid 处理，本任务不扩大其错误合同。
func employeeCapabilityRejected(err error) bool {
	return errors.Is(err, assetlibrary.ErrForbidden) || errors.Is(err, assetlibrary.ErrInvalid) || errors.Is(err, assetlibrary.ErrNotFound) ||
		errors.Is(err, capabilityregistry.ErrForbidden) || errors.Is(err, capabilityregistry.ErrInvalid) || errors.Is(err, capabilityregistry.ErrNotFound) || errors.Is(err, capabilityregistry.ErrYanked)
}

func normalizedManagedCapabilityRef(ref assetlibrary.ManagedCapabilityReference) (assetlibrary.ManagedCapabilityReference, bool) {
	ref.Kind, ref.Name, ref.Version, ref.AssetID = strings.TrimSpace(ref.Kind), strings.TrimSpace(ref.Name), strings.TrimSpace(ref.Version), strings.TrimSpace(ref.AssetID)
	digest, ok := canonicalEmployeeCapabilityDigest(ref.Digest)
	if !ok || (ref.Kind != "skill" && ref.Kind != "mcp") || ref.Name == "" || ref.Version == "latest" || !versioned.ValidSemVer(ref.Version) {
		return assetlibrary.ManagedCapabilityReference{}, false
	}
	ref.Digest = digest
	return ref, true
}

func (catalog employeeCapabilityCatalog) assetReferenceCandidate(ctx context.Context, principal identity.Principal, workspaceID string, ref assetlibrary.ManagedCapabilityReference) (workspaceagent.EmployeeCapabilityCandidate, bool, error) {
	asset, err := catalog.assets.Get(ctx, principal, ref.AssetID)
	if errors.Is(err, assetlibrary.ErrNotFound) || errors.Is(err, assetlibrary.ErrForbidden) {
		return workspaceagent.EmployeeCapabilityCandidate{}, false, nil
	}
	if err != nil {
		return workspaceagent.EmployeeCapabilityCandidate{}, false, mapEmployeeCapabilityQueryError(err)
	}
	if asset.Kind != assetlibrary.Kind(ref.Kind) || asset.Status != assetlibrary.StatusActive {
		return workspaceagent.EmployeeCapabilityCandidate{}, false, nil
	}
	if asset.RegistryCapabilityID != "" {
		deprecated, err := catalog.legacyReferenceDeprecated(ctx, principal, workspaceID, ref)
		if err != nil {
			return workspaceagent.EmployeeCapabilityCandidate{}, false, err
		}
		if deprecated {
			return workspaceagent.EmployeeCapabilityCandidate{}, false, nil
		}
	}
	value := workspaceagent.EmployeeCapabilityCandidate{
		Kind: ref.Kind, Name: ref.Name, DisplayName: firstNonEmpty(asset.DisplayName, ref.Name),
		Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID, Scope: string(asset.Scope),
	}
	if release, ok := assetReleaseVersion(asset, ref.Version); ok {
		value.Description = assetCapabilityDescription(ref.Kind, release.Content)
	}
	return value, true, nil
}

// legacyReferenceCandidate 只做展示字段补充；引用本身已通过实时校验。
func (catalog employeeCapabilityCatalog) legacyReferenceCandidate(ctx context.Context, principal identity.Principal, workspaceID string, ref assetlibrary.ManagedCapabilityReference) workspaceagent.EmployeeCapabilityCandidate {
	value := workspaceagent.EmployeeCapabilityCandidate{Kind: ref.Kind, Name: ref.Name, DisplayName: ref.Name, Version: ref.Version, Digest: ref.Digest}
	if catalog.registry == nil {
		return value
	}
	values, err := catalog.registry.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: capabilityregistry.Kind(ref.Kind), IncludeDeprecated: true, IncludeInternal: true})
	if err != nil {
		return value
	}
	for _, capability := range values {
		if capability.Name == ref.Name {
			value.DisplayName, value.Scope = firstNonEmpty(capability.DisplayName, ref.Name), string(capability.Scope)
			break
		}
	}
	return value
}

// legacyReferenceDeprecated 只检查 Resolve 实际选中的那个发布版本，避免同名其他
// 作用域的弃用版本误伤当前引用。
func (catalog employeeCapabilityCatalog) legacyReferenceDeprecated(ctx context.Context, principal identity.Principal, workspaceID string, ref assetlibrary.ManagedCapabilityReference) (bool, error) {
	resolved, ok, err := catalog.resolveLegacyReference(ctx, principal, workspaceID, ref)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	if len(resolved.Warnings) > 0 {
		return true, nil
	}
	return catalog.legacyLockDeprecated(ctx, principal, workspaceID, resolved.Locks[0])
}

func (catalog employeeCapabilityCatalog) resolveLegacyReference(ctx context.Context, principal identity.Principal, workspaceID string, ref assetlibrary.ManagedCapabilityReference) (capabilityregistry.ResolveResult, bool, error) {
	if catalog.registry == nil {
		return capabilityregistry.ResolveResult{}, false, nil
	}
	resolved, err := catalog.registry.Resolve(ctx, principal, capabilityregistry.ResolveRequest{WorkspaceID: workspaceID, References: []capabilityregistry.CapabilityReference{{Kind: capabilityregistry.Kind(ref.Kind), Name: ref.Name, Version: ref.Version, Required: true}}})
	if err != nil {
		if employeeCapabilityRejected(err) {
			return capabilityregistry.ResolveResult{}, false, nil
		}
		return capabilityregistry.ResolveResult{}, false, mapEmployeeCapabilityQueryError(err)
	}
	return resolved, len(resolved.Locks) == 1, nil
}

func (catalog employeeCapabilityCatalog) legacyLockDeprecated(ctx context.Context, principal identity.Principal, workspaceID string, lock capabilityregistry.CapabilityLock) (bool, error) {
	values, err := catalog.registry.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: lock.Kind, IncludeDeprecated: true, IncludeInternal: true})
	if err != nil {
		if employeeCapabilityRejected(err) {
			return false, nil
		}
		return false, mapEmployeeCapabilityQueryError(err)
	}
	for _, capability := range values {
		if capability.Name != lock.Name || capability.Scope != lock.Scope || capability.WorkspaceID != lock.WorkspaceID {
			continue
		}
		for _, release := range capability.Releases {
			if release.Version == lock.Version {
				return release.DeprecatedAt != nil || release.YankedAt != nil, nil
			}
		}
	}
	return false, nil
}
