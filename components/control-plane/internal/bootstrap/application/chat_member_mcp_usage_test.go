package application

import (
	"errors"
	"testing"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestChatMemberMCPUsageChecksLegacyScopeVersionAndRevocation(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	for _, scenario := range []struct {
		scope capabilityregistry.Scope
		id    string
	}{
		{capabilityregistry.ScopePublic, "public/weather"},
		{capabilityregistry.ScopeWorkspace, "workspace/workspace/weather"},
	} {
		t.Run(string(scenario.scope), func(t *testing.T) {
			capability := capabilityregistry.Capability{Kind: capabilityregistry.KindMCP, Scope: scenario.scope, WorkspaceID: "workspace", OwnerUserID: "user", Name: "weather", Releases: []capabilityregistry.Release{{Version: "1.0.0"}, {Version: "2.0.0"}}}
			registry := &fakeManagedCapabilities{list: []capabilityregistry.Capability{capability}}
			authorizer := chatMemberMCPUsageAuthorizer{Registry: registry}
			id := scenario.id
			for _, version := range []string{"1.0.0", "2.0.0"} {
				if name, err := authorizer.AuthorizeMemberMCPUsage(t.Context(), principal, "workspace", id, version); err != nil || name != "weather" {
					t.Fatalf("legacy release %s unavailable: %s %v", version, name, err)
				}
			}
			for _, request := range []struct{ workspace, id, version string }{{"foreign", id, "1.0.0"}, {"workspace", id, "3.0.0"}, {"workspace", "foreign/" + id, "1.0.0"}} {
				if _, err := authorizer.AuthorizeMemberMCPUsage(t.Context(), principal, request.workspace, request.id, request.version); err == nil {
					t.Fatal("scope or version retargeted")
				}
			}
			now := time.Now()
			registry.list[0].Releases[0].YankedAt = &now
			if _, err := authorizer.AuthorizeMemberMCPUsage(t.Context(), principal, "workspace", id, "1.0.0"); err == nil {
				t.Fatal("yanked release visible")
			}
			registry.list = nil
			if _, err := authorizer.AuthorizeMemberMCPUsage(t.Context(), principal, "workspace", id, "2.0.0"); err == nil {
				t.Fatal("revoked capability visible")
			}
			registry.err = errors.New("catalog unavailable")
			if _, err := authorizer.AuthorizeMemberMCPUsage(t.Context(), principal, "workspace", id, "2.0.0"); !errors.Is(err, registry.err) {
				t.Fatalf("catalog failure hidden: %v", err)
			}
		})
	}
	if _, err := (chatMemberMCPUsageAuthorizer{}).AuthorizeMemberMCPUsage(t.Context(), principal, "workspace", "public/weather", "1.0.0"); err == nil {
		t.Fatal("missing legacy catalog allowed")
	}
}

func TestChatMemberMCPUsageRejectsUnknownLegacyScope(t *testing.T) {
	t.Parallel()
	capability := capabilityregistry.Capability{Kind: capabilityregistry.KindMCP, Scope: capabilityregistry.Scope("unknown"), Name: "weather", Releases: []capabilityregistry.Release{{Version: "1.0.0"}}}
	if id := legacyMemberMCPID(capability); id != "" {
		t.Fatalf("unknown scope produced identity %q", id)
	}
	authorizer := chatMemberMCPUsageAuthorizer{Registry: &fakeManagedCapabilities{list: []capabilityregistry.Capability{capability}}}
	principal := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	if name, err := authorizer.AuthorizeMemberMCPUsage(t.Context(), principal, "workspace", "public/weather", "1.0.0"); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || name != "" {
		t.Fatalf("unknown scope exposed capability: %q %v", name, err)
	}
}

func TestChatMemberMCPUsageChecksExactMarketplaceRelease(t *testing.T) {
	t.Parallel()
	catalog := &stubCatalog{resolved: assetlibrary.ResolvedCapability{Name: "get-weather"}}
	authorizer := chatMemberMCPUsageAuthorizer{Assets: catalog}
	if name, err := authorizer.AuthorizeMemberMCPUsage(t.Context(), iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}, "workspace", "weather", "1.2.3"); err != nil || name != "get-weather" || catalog.last != "workspace mcp/weather@1.2.3" {
		t.Fatalf("release authority lost: %s %v", catalog.last, err)
	}
	catalog.err = assetlibrary.ErrForbidden
	if _, err := authorizer.AuthorizeMemberMCPUsage(t.Context(), iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}, "workspace", "weather", "1.2.3"); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("revoked release allowed: %v", err)
	}
	if _, err := (chatMemberMCPUsageAuthorizer{}).AuthorizeMemberMCPUsage(t.Context(), iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}, "workspace", "weather", "1.2.3"); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing authority: %v", err)
	}
}
