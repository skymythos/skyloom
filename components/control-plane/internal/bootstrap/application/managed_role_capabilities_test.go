package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type fakeManagedCapabilities struct {
	request capabilityregistry.ResolveRequest
	result  capabilityregistry.ResolveResult
	list    []capabilityregistry.Capability
	err     error
}

func (f *fakeManagedCapabilities) Resolve(_ context.Context, _ identity.Principal, r capabilityregistry.ResolveRequest) (capabilityregistry.ResolveResult, error) {
	f.request = r
	return f.result, f.err
}
func (f *fakeManagedCapabilities) List(_ context.Context, _ identity.Principal, _ capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
	return append([]capabilityregistry.Capability(nil), f.list...), f.err
}
func TestManagedRoleCapabilitiesRequireCurrentVisibilityAndExactDigest(t *testing.T) {
	t.Parallel()
	principal := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	digest := strings.Repeat("a", 64)
	refs := []assetlibrary.ManagedCapabilityReference{{Kind: "skill", Name: "review", Version: "1.0.0", Digest: digest}}
	registry := &fakeManagedCapabilities{result: capabilityregistry.ResolveResult{Locks: []capabilityregistry.CapabilityLock{{Kind: capabilityregistry.KindSkill, Name: "review", Version: "1.0.0", SHA256: digest}}}}
	validator := managedRoleCapabilities{registry: registry}
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "workspace", refs); err != nil {
		t.Fatal(err)
	}
	if registry.request.WorkspaceID != "workspace" || registry.request.References[0].Version != "1.0.0" {
		t.Fatal("unfrozen registry request")
	}
	registry.result.Locks[0].SHA256 = strings.Repeat("b", 64)
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "workspace", refs); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("shadowed release accepted: %v", err)
	}
	registry.err = capabilityregistry.ErrYanked
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "workspace", refs); !errors.Is(err, capabilityregistry.ErrYanked) {
		t.Fatalf("yanked release accepted: %v", err)
	}
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "other", nil); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatal("cross workspace empty role accepted")
	}
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "workspace", nil); err != nil {
		t.Fatal("plain role rejected", err)
	}
}

func TestManagedRoleCapabilitiesRejectLocalMCPAndAcceptsExactRemoteRelease(t *testing.T) {
	t.Parallel()
	principal := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	digest := strings.Repeat("a", 64)
	lock := capabilityregistry.CapabilityLock{Kind: capabilityregistry.KindMCP, Name: "context", Version: "1.0.0", SHA256: digest, ManifestSHA256: "manifest", Scope: capabilityregistry.ScopePublic}
	registry := &fakeManagedCapabilities{result: capabilityregistry.ResolveResult{Locks: []capabilityregistry.CapabilityLock{lock}}, list: []capabilityregistry.Capability{{Kind: capabilityregistry.KindMCP, Name: "context", Scope: capabilityregistry.ScopePublic, Releases: []capabilityregistry.Release{{Version: "1.0.0", SHA256: digest, ManifestSHA: "manifest", Manifest: capabilityregistry.Manifest{Raw: "spec:\n  type: local\n"}}}}}}
	validator := managedRoleCapabilities{registry: registry}
	refs := []assetlibrary.ManagedCapabilityReference{{Kind: "mcp", Name: "context", Version: "1.0.0", Digest: "sha256:" + digest}}
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "workspace", refs); !errors.Is(err, ErrManagedRoleLocalMCPUnsupported) {
		t.Fatalf("local MCP accepted: %v", err)
	}
	registry.list[0].Releases[0].Manifest.Raw = "spec:\n  type: remote\n"
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "workspace", refs); err != nil {
		t.Fatalf("remote MCP rejected: %v", err)
	}
	registry.list[0].Releases[0].Manifest.Raw = "spec:\n  type: remote\n  connectorSlots: [jira]\n"
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "workspace", refs); err != nil {
		t.Fatalf("declared connector slot rejected: %v", err)
	}
}

func TestRemoteMCPRequiresConnectorOnlyForPublishedCredentialRequirements(t *testing.T) {
	t.Parallel()
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	digest := strings.Repeat("a", 64)
	lock := capabilityregistry.CapabilityLock{Kind: capabilityregistry.KindMCP, Name: "public", Version: "1.0.0", SHA256: digest, ManifestSHA256: "manifest", Scope: capabilityregistry.ScopePublic}
	registry := &fakeManagedCapabilities{result: capabilityregistry.ResolveResult{Locks: []capabilityregistry.CapabilityLock{lock}}, list: []capabilityregistry.Capability{{Kind: capabilityregistry.KindMCP, Name: "public", Scope: capabilityregistry.ScopePublic, Releases: []capabilityregistry.Release{{Version: "1.0.0", SHA256: digest, ManifestSHA: "manifest", Manifest: capabilityregistry.Manifest{Raw: "spec:\n  type: remote\n"}}}}}}
	v := managedRoleCapabilities{registry: registry}
	refs := []assetlibrary.ManagedCapabilityReference{{Kind: "mcp", Name: "public", Version: "1.0.0", Digest: "sha256:" + digest}}
	if required, err := v.RequiresConnector(t.Context(), p, "workspace", refs); err != nil || required {
		t.Fatalf("public MCP: %v %v", required, err)
	}
	registry.list[0].Releases[0].Manifest.Raw = "spec:\n  type: remote\n  connectorSlots: [jira]\n  credentialHeaders: {Authorization: JIRA_TOKEN}\n"
	if required, err := v.RequiresConnector(t.Context(), p, "workspace", refs); err != nil || !required {
		t.Fatalf("authenticated MCP: %v %v", required, err)
	}
	registry.list[0].Releases[0].SHA256 = strings.Repeat("b", 64)
	if _, err := v.RequiresConnector(t.Context(), p, "workspace", refs); err == nil {
		t.Fatal("unpublished metadata accepted")
	}
}
