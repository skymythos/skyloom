package envbinding

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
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

func TestProjectedRegistrySkillEnvironmentPreviewAndAuthorization(t *testing.T) {
	t.Parallel()
	const ws = "ws-eng"
	digest := strings.Repeat("e", 64)
	regSkill := capabilityregistry.Capability{
		ID:          "workspace_private:" + ws + ":skill:single-condition-check",
		Scope:       capabilityregistry.ScopeWorkspace,
		WorkspaceID: ws,
		Kind:        capabilityregistry.KindSkill,
		Name:        "single-condition-check",
		Releases:    []capabilityregistry.Release{{Version: "1.0.0", SHA256: digest}},
	}
	projectedID := automation.RegistrySkillAssetID(regSkill.ID)
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err = assets.SetRegistrySkills(environmentCapabilityStub{value: regSkill}); err != nil {
		t.Fatal(err)
	}
	authorizer := ArtifactAuthorizer{Agents: assets, Capabilities: environmentCapabilityStub{value: regSkill, managed: false}}
	member := identity.Principal{
		SubjectID:    "member-1",
		WorkspaceIDs: []string{ws},
		Memberships:  []identity.Membership{{WorkspaceID: ws, Role: identity.WorkspaceMember}},
	}
	outsider := identity.Principal{SubjectID: "outsider", WorkspaceIDs: []string{"other-ws"}}

	ref := environmentconfig.ArtifactRef{Kind: environmentconfig.ArtifactSkill, ID: projectedID, Version: "1.0.0", WorkspaceID: ws}
	for _, action := range []environmentconfig.Action{environmentconfig.ActionRead, environmentconfig.ActionConfigure, environmentconfig.ActionUse} {
		if err := authorizer.AuthorizeArtifact(t.Context(), member, ref, action); err != nil {
			t.Fatalf("member projected registry skill %s failed: %v", action, err)
		}
	}
	if !errors.Is(authorizer.AuthorizeArtifact(t.Context(), member, ref, environmentconfig.ActionManage), environmentconfig.ErrForbidden) {
		t.Fatal("non-manager granted ActionManage on projected registry skill")
	}
	if !errors.Is(authorizer.AuthorizeArtifact(t.Context(), outsider, ref, environmentconfig.ActionConfigure), environmentconfig.ErrForbidden) {
		t.Fatal("outsider workspace granted access to workspace registry skill")
	}
	if !errors.Is(authorizer.AuthorizeArtifact(t.Context(), member, environmentconfig.ArtifactRef{Kind: environmentconfig.ArtifactSkill, ID: projectedID, Version: "9.9.9", WorkspaceID: ws}, environmentconfig.ActionConfigure), environmentconfig.ErrNotFound) {
		t.Fatal("non-existent registry skill release did not return ErrNotFound")
	}

	cipher, err := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	managedAuth := ArtifactAuthorizer{Agents: assets, Capabilities: environmentCapabilityStub{value: regSkill, managed: true}}
	envSvc, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher, managedAuth)
	if err != nil {
		t.Fatal(err)
	}
	if err = envSvc.SetCapabilityResolver(EnvironmentCapabilityResolver{Assets: assets}); err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{
		SubjectID:    "admin-1",
		WorkspaceIDs: []string{ws},
		Memberships:  []identity.Membership{{WorkspaceID: ws, Role: identity.WorkspaceAdmin}},
	}
	skillRef := "skill/" + projectedID + "@1.0.0"
	createdEnv, err := envSvc.SaveEnvironment(t.Context(), admin, environmentconfig.SaveEnvironmentRequest{
		Environment: environmentconfig.Environment{
			WorkspaceID:  ws,
			Name:         "issue-workspace",
			Capabilities: []environmentconfig.Capability{{Kind: "skill", Ref: skillRef}},
		},
	})
	if err != nil {
		t.Fatalf("CreateEnvironment with projected registry skill: %v", err)
	}
	preview, err := envSvc.Preview(t.Context(), member, environmentconfig.ResolveRequest{
		ArtifactKind:    environmentconfig.ArtifactSkill,
		ArtifactID:      projectedID,
		ArtifactVersion: "1.0.0",
		TemplateVersion: "1.0.0",
		WorkspaceID:     ws,
		EnvironmentID:   createdEnv.ID,
	})
	if err != nil || !preview.Ready || len(preview.MissingKeys) != 0 {
		t.Fatalf("source-only projected registry skill Preview = %+v, err = %v", preview, err)
	}

	if _, err = envSvc.SaveTemplate(t.Context(), admin, environmentconfig.SaveTemplateRequest{
		ArtifactKind:    environmentconfig.ArtifactSkill,
		ArtifactID:      projectedID,
		ArtifactVersion: "1.0.0",
		WorkspaceID:     ws,
		Content:         json.RawMessage(`{"files":[{"path":"SKILL.md","content":{"kind":"envRef","key":"REQUIRED_SKILL_VAR"}}]}`),
	}); err != nil {
		t.Fatalf("SaveTemplate on projected registry skill: %v", err)
	}
	previewWithTpl, err := envSvc.Preview(t.Context(), member, environmentconfig.ResolveRequest{
		ArtifactKind:    environmentconfig.ArtifactSkill,
		ArtifactID:      projectedID,
		ArtifactVersion: "1.0.0",
		TemplateVersion: "1.0.0",
		WorkspaceID:     ws,
		EnvironmentID:   createdEnv.ID,
	})
	if err != nil || previewWithTpl.Ready || len(previewWithTpl.MissingKeys) != 1 || !strings.Contains(previewWithTpl.MissingKeys[0], "REQUIRED_SKILL_VAR") {
		t.Fatalf("templated projected registry skill Preview = %+v, err = %v", previewWithTpl, err)
	}
}
