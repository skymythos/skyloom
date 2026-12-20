package application

import (
	"context"
	"errors"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// searchPublishedAgents 只返回已发布、可被新员工参考的托管角色员工。
func (catalog employeeCapabilityCatalog) searchPublishedAgents(ctx context.Context, principal identity.Principal, workspaceID, query string, limit int) ([]workspaceagent.EmployeeCapabilityCandidate, error) {
	if catalog.assets == nil {
		return nil, workspaceagent.ErrQueryToolUnavailable
	}
	result, err := catalog.assets.Search(ctx, principal, assetlibrary.SearchRequest{WorkspaceID: workspaceID, Kind: assetlibrary.KindAgent, Query: query, Limit: limit})
	if err != nil {
		return nil, mapEmployeeCapabilityQueryError(err)
	}
	candidates := []workspaceagent.EmployeeCapabilityCandidate{}
	for _, match := range result.Assets {
		asset, err := catalog.assets.Get(ctx, principal, match.ID)
		if errors.Is(err, assetlibrary.ErrNotFound) || errors.Is(err, assetlibrary.ErrForbidden) {
			continue
		}
		if err != nil {
			return nil, mapEmployeeCapabilityQueryError(err)
		}
		if value, ok, err := catalog.publishedAgentCandidate(ctx, principal, workspaceID, asset, false); err != nil {
			return nil, err
		} else if ok {
			candidates = append(candidates, value)
		}
	}
	return candidates, nil
}

func (catalog employeeCapabilityCatalog) publishedAgentCandidate(ctx context.Context, principal identity.Principal, workspaceID string, asset assetlibrary.Asset, includeRefs bool) (workspaceagent.EmployeeCapabilityCandidate, bool, error) {
	role, value, ok := catalog.publishedAgentValue(asset)
	if !ok {
		return workspaceagent.EmployeeCapabilityCandidate{}, false, nil
	}
	if includeRefs {
		references, err := catalog.agentCapabilityRefs(ctx, principal, workspaceID, role)
		if err != nil {
			return workspaceagent.EmployeeCapabilityCandidate{}, false, err
		}
		value.CapabilityRefs = references
	}
	return value, true, nil
}

func (catalog employeeCapabilityCatalog) publishedAgentValue(asset assetlibrary.Asset) (*assetlibrary.ManagedRoleSpec, workspaceagent.EmployeeCapabilityCandidate, bool) {
	if asset.Kind != assetlibrary.KindAgent || asset.Status != assetlibrary.StatusActive || asset.RegistryCapabilityID != "" {
		return nil, workspaceagent.EmployeeCapabilityCandidate{}, false
	}
	release, ok := selectableAssetRelease(asset)
	if !ok {
		return nil, workspaceagent.EmployeeCapabilityCandidate{}, false
	}
	parsed, err := assetlibrary.ParseAgentContent(release.Content)
	if err != nil || parsed.ManagedRole == nil {
		return nil, workspaceagent.EmployeeCapabilityCandidate{}, false
	}
	digest, ok := canonicalEmployeeCapabilityDigest(release.Digest)
	if !ok {
		return nil, workspaceagent.EmployeeCapabilityCandidate{}, false
	}
	role := parsed.ManagedRole
	value := workspaceagent.EmployeeCapabilityCandidate{
		Kind: "agent", Name: asset.Name, DisplayName: firstNonEmpty(role.DisplayName, asset.DisplayName, asset.Name),
		Description: strings.TrimSpace(role.Description), Version: release.Version, Digest: digest, AssetID: asset.ID, Scope: string(asset.Scope),
	}
	return role, value, true
}

func (catalog employeeCapabilityCatalog) agentCapabilityRefs(ctx context.Context, principal identity.Principal, workspaceID string, role *assetlibrary.ManagedRoleSpec) ([]workspaceagent.EmployeeCapabilityRef, error) {
	references := []workspaceagent.EmployeeCapabilityRef{}
	seen := map[string]struct{}{}
	for _, ref := range role.CapabilityRefs {
		candidate, ok, err := catalog.managedReferenceCandidate(ctx, principal, workspaceID, assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		reference := workspaceagent.EmployeeCapabilityRef{Kind: candidate.Kind, Name: candidate.Name, Version: candidate.Version, Digest: candidate.Digest, AssetID: candidate.AssetID}
		key := reference.Kind + "\x00" + reference.Name + "\x00" + reference.Version + "\x00" + reference.Digest + "\x00" + reference.AssetID
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		references = append(references, reference)
	}
	return references, nil
}
