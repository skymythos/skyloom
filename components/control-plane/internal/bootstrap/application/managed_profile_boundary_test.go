package application

import (
	"context"
	"errors"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestProfileReferencesRequireTheAuthorizedFrozenRelease(t *testing.T) {
	t.Parallel()
	_, ref, principal := managedAssetFixture()
	refs := []collaborationrun.CapabilityRef{{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest}}
	if _, err := managedProfileReferences(collaboration.AgentLock{}, refs); !errors.Is(err, collaborationrun.ErrInvalid) {
		t.Fatalf("missing role definition accepted: %v", err)
	}
	if _, err := (roleAutoExecution{}).authorizedProfileReferences(t.Context(), principal, "ws", "agent", "release", refs); !errors.Is(err, collaborationrun.ErrAuthorityDependency) {
		t.Fatalf("missing publication authority accepted: %v", err)
	}
	roles := &ensurePreparer{lock: collaboration.AgentLock{ReleaseID: "release", ManagedRole: &assetlibrary.ManagedRoleSpec{CapabilityRefs: []assetlibrary.ManagedCapabilityReference{ref}}}}
	execution := roleAutoExecution{roles: roles}
	if _, err := execution.authorizedProfileReferences(t.Context(), principal, "ws", "agent", "revoked", refs); !errors.Is(err, collaboration.ErrAgentUnavailable) {
		t.Fatalf("unavailable publication accepted: %v", err)
	}
	got, err := execution.authorizedProfileReferences(t.Context(), principal, "ws", "agent", "release", refs)
	if err != nil || len(got) != 1 || got[0].AssetID != ref.AssetID {
		t.Fatalf("frozen asset identity not restored: %#v, %v", got, err)
	}
	legacy, err := profileConnectorReferences(refs, nil)
	if err != nil || len(legacy) != 1 || legacy[0].AssetID != "" || legacy[0].Name != ref.Name {
		t.Fatalf("legacy profile changed: %#v, %v", legacy, err)
	}
	got, err = profileConnectorReferences(refs, []collaboration.AgentLock{roles.lock})
	if err != nil || len(got) != 1 || got[0].AssetID != ref.AssetID {
		t.Fatalf("connector check lost exact asset: %#v, %v", got, err)
	}
}

type groupAssetCatalog struct {
	*stubCatalog
	asset assetlibrary.Asset
	err   error
}

func (c groupAssetCatalog) Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error) {
	return c.asset, c.err
}

func TestGroupAssetChecksCurrentAccessAndSelectedReleaseVisibility(t *testing.T) {
	t.Parallel()
	catalog, ref, principal := managedAssetFixture()
	for _, tc := range []struct {
		name   string
		assets appenv.CapabilityCatalog
		want   string
	}{
		{"missing reader", catalog, "capability_check_unavailable"},
		{"revoked", groupAssetCatalog{stubCatalog: catalog, err: assetlibrary.ErrForbidden}, "capability_unavailable"},
		{"missing version", groupAssetCatalog{stubCatalog: catalog, asset: assetlibrary.Asset{Releases: []assetlibrary.Release{{Version: "9.0.0"}}}}, "capability_unavailable"},
		{"private", groupAssetCatalog{stubCatalog: catalog, asset: assetlibrary.Asset{Scope: assetlibrary.ScopePublic, Releases: []assetlibrary.Release{{Version: ref.Version, Scope: assetlibrary.ScopeWorkspace}}}}, "group_scope_not_shared"},
		{"public release", groupAssetCatalog{stubCatalog: catalog, asset: assetlibrary.Asset{Scope: assetlibrary.ScopePublic, Releases: []assetlibrary.Release{{Version: ref.Version, Scope: assetlibrary.ScopePublic}}}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			validator := managedRoleCapabilities{assets: tc.assets}
			if reason := validator.sharedGroupCapabilities(t.Context(), principal, "ws", []assetlibrary.ManagedCapabilityReference{ref}); reason != tc.want {
				t.Fatalf("visibility decision = %q, want %q", reason, tc.want)
			}
		})
	}
}

func TestGroupLegacyReferencesKeepTheirVisibilityBoundary(t *testing.T) {
	t.Parallel()
	catalog, ref, principal := managedAssetFixture()
	legacy := ref
	legacy.AssetID = ""
	registry := &fakeManagedCapabilities{}
	validator := managedRoleCapabilities{registry: registry}
	refs := []assetlibrary.ManagedCapabilityReference{legacy}
	if reason := (managedRoleCapabilities{}).sharedGroupCapabilities(t.Context(), principal, "ws", refs); reason != "capability_check_unavailable" {
		t.Fatalf("missing registry accepted: %q", reason)
	}
	registry.err = capabilityregistry.ErrYanked
	if reason := validator.sharedGroupCapabilities(t.Context(), principal, "ws", refs); reason != "capability_unavailable" {
		t.Fatalf("yanked legacy release accepted: %q", reason)
	}
	registry.err = nil
	validator.assets = groupAssetCatalog{stubCatalog: catalog, asset: assetlibrary.Asset{Scope: assetlibrary.ScopeWorkspace, MaintenanceWorkspaceID: "ws", Releases: []assetlibrary.Release{{Version: ref.Version, Scope: assetlibrary.ScopeWorkspace}}}}
	if reason := validator.sharedGroupCapabilities(t.Context(), principal, "ws", append(refs, ref)); reason != "" {
		t.Fatalf("shared mixed references rejected: %q", reason)
	}
	if registry.request.WorkspaceID != "ws" || len(registry.request.References) != 1 || registry.request.References[0].Name != legacy.Name {
		t.Fatalf("UUID reference reached the legacy registry: %#v", registry.request)
	}
}
