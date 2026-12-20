package envbinding

import (
	"context"
	"errors"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
)

type environmentAgentStub struct{ asset assetlibrary.Asset }

func (s environmentAgentStub) Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error) {
	return s.asset, nil
}

type environmentCapabilityStub struct {
	value   capabilityregistry.Capability
	managed bool
}

func (s environmentCapabilityStub) GetManaged(context.Context, identity.Principal, capabilityregistry.Scope, string, capabilityregistry.Kind, string) (capabilityregistry.Capability, error) {
	if !s.managed {
		return capabilityregistry.Capability{}, capabilityregistry.ErrForbidden
	}
	return s.value, nil
}
func (s environmentCapabilityStub) List(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
	return []capabilityregistry.Capability{s.value}, nil
}
func TestEnvironmentAgentConfigurationRequiresCurrentMaintenanceAuthority(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := identity.Principal{SubjectID: "consumer", WorkspaceIDs: []string{"consumer-space"}}
	asset := assetlibrary.Asset{ID: "agent", Kind: assetlibrary.KindAgent, Scope: assetlibrary.ScopePublic, AuthorUserID: "author", MaintenanceWorkspaceID: "owner-space", Releases: []assetlibrary.Release{{Version: "1.0.0"}}}
	a := ArtifactAuthorizer{Agents: environmentAgentStub{asset}}
	ref := environmentconfig.ArtifactRef{Kind: environmentconfig.ArtifactAgent, ID: "agent", Version: "1.0.0"}
	if err := a.AuthorizeArtifact(ctx, p, ref, environmentconfig.ActionRead); err != nil {
		t.Fatal(err)
	}
	for _, action := range []environmentconfig.Action{environmentconfig.ActionManage, environmentconfig.ActionUse} {
		if !errors.Is(a.AuthorizeArtifact(ctx, p, ref, action), environmentconfig.ErrForbidden) {
			t.Fatalf("public visibility granted %s", action)
		}
	}
	p.SubjectID = "author"
	if !errors.Is(a.AuthorizeArtifact(ctx, p, ref, environmentconfig.ActionManage), environmentconfig.ErrForbidden) {
		t.Fatal("former author retained access after leaving maintenance workspace")
	}
	p.SubjectID = "member"
	p.WorkspaceIDs = []string{"owner-space"}
	for _, action := range []environmentconfig.Action{environmentconfig.ActionManage, environmentconfig.ActionConfigure, environmentconfig.ActionUse} {
		if err := a.AuthorizeArtifact(ctx, p, ref, action); err != nil {
			t.Fatalf("member action %s: %v", action, err)
		}
	}
	ref.Version = "9.0.0"
	if !errors.Is(a.AuthorizeArtifact(ctx, p, ref, environmentconfig.ActionManage), environmentconfig.ErrNotFound) {
		t.Fatal("invented release accepted")
	}
}
func TestEnvironmentCapabilityConfigurationChecksStoredIdentityAndExactRelease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"w"}}
	c := capabilityregistry.Capability{ID: "workspace_private:w:mcp:tools", Kind: capabilityregistry.KindMCP, Releases: []capabilityregistry.Release{{Version: "1.0.0"}}}
	ref := environmentconfig.ArtifactRef{Kind: environmentconfig.ArtifactMCP, ID: c.ID, Version: "1.0.0"}
	a := ArtifactAuthorizer{Capabilities: environmentCapabilityStub{c, true}}
	if err := a.AuthorizeArtifact(ctx, p, ref, environmentconfig.ActionManage); err != nil {
		t.Fatal(err)
	}
	ref.ID = "workspace_private:another:mcp:tools"
	if !errors.Is(a.AuthorizeArtifact(ctx, p, ref, environmentconfig.ActionManage), environmentconfig.ErrForbidden) {
		t.Fatal("locator substituted stored authority")
	}
	ref.ID = c.ID
	ref.Version = "2.0.0"
	if !errors.Is(a.AuthorizeArtifact(ctx, p, ref, environmentconfig.ActionManage), environmentconfig.ErrNotFound) {
		t.Fatal("invented capability version accepted")
	}
	ref.Version = "1.0.0"
	a.Capabilities = environmentCapabilityStub{c, false}
	if err := a.AuthorizeArtifact(ctx, p, ref, environmentconfig.ActionRead); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(a.AuthorizeArtifact(ctx, p, ref, environmentconfig.ActionUse), environmentconfig.ErrForbidden) {
		t.Fatal("catalog reader gained legacy shared values")
	}
}

func TestMarketplaceSkillEnvironmentTemplateAuthorization(t *testing.T) {
	t.Parallel()
	asset := assetlibrary.Asset{ID: "00000000-0000-4000-8000-000000000001", Kind: assetlibrary.KindSkill, Scope: assetlibrary.ScopeWorkspace, MaintenanceWorkspaceID: "ws", AuthorUserID: "alice", Releases: []assetlibrary.Release{{Version: "1.0.0"}}}
	p := identity.Principal{SubjectID: "alice", Memberships: []identity.Membership{{WorkspaceID: "ws", Role: identity.WorkspaceMember}}}
	authorizer := ArtifactAuthorizer{Agents: environmentAgentStub{asset}}
	ref := environmentconfig.ArtifactRef{Kind: environmentconfig.ArtifactSkill, ID: asset.ID, Version: "1.0.0"}
	for _, action := range []environmentconfig.Action{environmentconfig.ActionRead, environmentconfig.ActionManage, environmentconfig.ActionConfigure, environmentconfig.ActionUse} {
		if err := authorizer.AuthorizeArtifact(t.Context(), p, ref, action); err != nil {
			t.Fatalf("skill %s: %v", action, err)
		}
	}
	ref.Version = "9.0.0"
	if err := authorizer.AuthorizeArtifact(t.Context(), p, ref, environmentconfig.ActionUse); !errors.Is(err, environmentconfig.ErrNotFound) {
		t.Fatalf("unknown skill release %v", err)
	}
}

func TestMCPTemplateSeparatesTypedEnvironmentAndLegacyArtifactKeys(t *testing.T) {
	t.Parallel()
	raw := []byte(`{"mcpServers":{"weather-mcp":{"url":"https://weather.example.test/mcp","auth":{"type":"header"},"headers":{"X-Old":"{{artifact.OLD}}"},"parameterBindings":{"headers":{"X-Key":{"kind":"envRef","key":"WEATHER_MCP_API_KEY"},"X-Fixed":{"kind":"literal","value":"{{env.NOT_A_DEPENDENCY}}"}}}}}}`)
	asset := assetlibrary.Asset{ID: "mcp", Kind: assetlibrary.KindMCP, Status: assetlibrary.StatusActive, LatestVersion: "1.0.0", Revision: 1, Releases: []assetlibrary.Release{{Version: "1.0.0", Content: raw}}}
	source := MarketplaceMCPTemplateSource{Assets: environmentAgentStub{asset}}
	template, err := source.GetMCPTemplate(t.Context(), identity.Principal{SubjectID: "alice"}, environmentconfig.ArtifactRef{Kind: environmentconfig.ArtifactMCP, ID: "mcp", Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if len(template.PlatformKeys) != 1 || template.PlatformKeys[0] != "WEATHER_MCP_API_KEY" || len(template.OwnKeys) != 1 || template.OwnKeys[0] != "OLD" {
		t.Fatalf("incorrect template dependencies %+v", template)
	}
}
