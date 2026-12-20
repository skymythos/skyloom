package assetlibrary_test

import (
	"errors"
	"reflect"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func builtinFixture() []assetlibrary.BuiltinMCPDefinition {
	remote := func() *api.Source {
		return &api.Source{Type: "remote_mcp", URL: "https://mcp.example.test/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}}
	}
	return []assetlibrary.BuiltinMCPDefinition{{
		ID: "f9e6e7e2-07db-4b15-a2b4-80228b76d93a", Name: "business-tools", DisplayName: "business-tools",
		Releases: []assetlibrary.BuiltinMCPRelease{
			{Version: "2.0.0", AllowedTools: []string{"new_tool"}, Source: remote()},
			{Version: "1.0.0", AllowedTools: []string{"old_tool"}, Source: remote()},
		},
	}}
}

func TestBuiltinMCPIsStablePublicReadOnlyAndResolvable(t *testing.T) {
	repository := assetlibrarytest.NewMemoryRepository()
	service, _ := assetlibrary.New(repository)
	definitions := builtinFixture()
	if err := service.SetBuiltinMCPs(definitions); err != nil {
		t.Fatal(err)
	}
	enableBuiltinPolicy(t, service, definitions[0].ID)
	member := principal("member", "workspace-a", identity.WorkspaceMember)
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	admin.Roles = append(admin.Roles, identity.RoleSystemAdmin)
	assetID := definitions[0].ID
	first, err := service.Get(t.Context(), member, assetID)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Builtin || first.Kind != assetlibrary.KindMCP || first.Scope != assetlibrary.ScopePublic || first.Draft != nil ||
		first.AuthorUserID != "" || first.MaintenanceWorkspaceID != "" || first.LatestVersion != "2.0.0" || len(first.Releases) != 2 {
		t.Fatalf("builtin asset = %#v", first)
	}
	if _, err := repository.Get(t.Context(), assetID); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("persistent repository = %v", err)
	}
	for _, request := range []assetlibrary.ListRequest{{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindMCP}, {Scope: assetlibrary.ScopePublic}} {
		listed, err := service.List(t.Context(), member, request)
		if err != nil || len(listed) != 1 || listed[0].ID != assetID {
			t.Fatalf("List(%#v) = %#v, %v", request, listed, err)
		}
	}
	for _, scope := range []assetlibrary.Scope{assetlibrary.ScopeWorkspace} {
		listed, err := service.List(t.Context(), member, assetlibrary.ListRequest{Scope: scope, Kind: assetlibrary.KindMCP, WorkspaceID: "workspace-a"})
		if err != nil || len(listed) != 0 {
			t.Fatalf("List(%s) = %#v, %v", scope, listed, err)
		}
	}
	for _, version := range []string{"1.0.0", "2.0.0"} {
		ref := automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: assetID, Version: version}
		resolved, err := service.ResolveCapability(t.Context(), member, "workspace-a", ref)
		if err != nil || resolved.MCP == nil || resolved.MCP.Source.Type != "remote_mcp" || resolved.MCP.Name != "business-tools" || resolved.MCP.URL != "https://mcp.example.test/mcp" {
			t.Fatalf("ResolveCapability(%s) = %#v, %v", version, resolved, err)
		}
	}
	if _, err := service.ResolveCapability(t.Context(), member, "workspace-b", automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: assetID, Version: "1.0.0"}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("cross-workspace resolve = %v", err)
	}
	if _, err := service.Get(t.Context(), identity.Principal{}, assetID); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("anonymous Get = %v", err)
	}
	if _, err := service.Get(t.Context(), admin, assetID); err != nil {
		t.Fatalf("admin Get = %v", err)
	}
	if err := service.SetBuiltinMCPs(builtinFixture()); err != nil {
		t.Fatalf("equivalent install = %v", err)
	}
	again, err := service.Get(t.Context(), member, assetID)
	if err != nil || !reflect.DeepEqual(first, again) {
		t.Fatalf("reinstalled asset = %#v, %v", again, err)
	}
	for _, release := range first.Releases {
		keys, err := assetlibrary.MCPArtifactKeys(release.Content)
		if err != nil || len(keys) != 0 {
			t.Fatalf("artifact keys = %v, %v", keys, err)
		}
	}
	if err := service.SetBuiltinMCPs(nil); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("changed install = %v", err)
	}
}

func TestBuiltinMCPRejectsAllMutationsAndForgery(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err := service.SetBuiltinMCPs(builtinFixture()); err != nil {
		t.Fatal(err)
	}
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	admin.Roles = append(admin.Roles, identity.RoleSystemAdmin)
	id := builtinFixture()[0].ID
	content := []byte(`{"mcpServers":{"business-tools":{"type":"builtin_mcp","url":"","auth":{"type":"none"},"allowedTools":["old_tool"]}}}`)
	if _, err := service.Create(t.Context(), admin, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "forged", DisplayName: "Forged", Content: content}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("forged Create = %v", err)
	}
	if _, err := service.Create(t.Context(), admin, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "business-tools", DisplayName: "Collision", Content: []byte(`{"mcpServers":{"business-tools":{"url":"https://mcp.example.test"}}}`)}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("reserved name = %v", err)
	}
	if _, err := service.SaveDraft(t.Context(), admin, assetlibrary.SaveDraftRequest{AssetID: id, Scope: assetlibrary.ScopePublic, Content: content}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("SaveDraft = %v", err)
	}
	request := assetlibrary.LifecycleRequest{AssetID: id, Scope: assetlibrary.ScopePublic}
	if err := service.DeleteDraft(t.Context(), admin, request); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("DeleteDraft = %v", err)
	}
	if _, err := service.DiscardDraft(t.Context(), admin, request); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("DiscardDraft = %v", err)
	}
	if _, err := service.Unpublish(t.Context(), admin, request); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("Unpublish = %v", err)
	}
	if _, err := service.Publish(t.Context(), admin, assetlibrary.PublishRequest{AssetID: id, Scope: assetlibrary.ScopePublic, Version: "3.0.0", Notes: "new"}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("Publish = %v", err)
	}
	if _, err := service.Promote(t.Context(), admin, assetlibrary.PromoteRequest{AssetID: id, FromScope: assetlibrary.ScopePublic, TargetScope: assetlibrary.ScopeWorkspace, Version: "3.0.0"}); !errors.Is(err, assetlibrary.ErrInvalidTransition) {
		t.Fatalf("Promote = %v", err)
	}
	value, _ := assetlibrary.GetRepository(service).Get(t.Context(), id)
	value.Revision++
	if _, err := assetlibrary.GetRepository(service).Save(t.Context(), value, 0, "test"); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("repository Save = %v", err)
	}
}

func TestBuiltinMCPRegistrationRejectsInvalidDefinitions(t *testing.T) {
	tests := map[string]func(*assetlibrary.BuiltinMCPDefinition){
		"bad id":             func(d *assetlibrary.BuiltinMCPDefinition) { d.ID = "invalid" },
		"bad name":           func(d *assetlibrary.BuiltinMCPDefinition) { d.Name = "Bad Name" },
		"mixed displayName":  func(d *assetlibrary.BuiltinMCPDefinition) { d.DisplayName = "Fusion 项目" },
		"spaced displayName": func(d *assetlibrary.BuiltinMCPDefinition) { d.DisplayName = "business tools" },
		"empty displayName":  func(d *assetlibrary.BuiltinMCPDefinition) { d.DisplayName = "" },
		"no releases":        func(d *assetlibrary.BuiltinMCPDefinition) { d.Releases = nil },
		"bad version":        func(d *assetlibrary.BuiltinMCPDefinition) { d.Releases[0].Version = "v2" },
		"bad prerelease":     func(d *assetlibrary.BuiltinMCPDefinition) { d.Releases[0].Version = "2.0.0-01" },
		"duplicate version":  func(d *assetlibrary.BuiltinMCPDefinition) { d.Releases[1].Version = "2.0.0" },
		"missing source":     func(d *assetlibrary.BuiltinMCPDefinition) { d.Releases[0].Source = nil },
		"duplicate tools":    func(d *assetlibrary.BuiltinMCPDefinition) { d.Releases[0].AllowedTools = []string{"x", "x"} },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			definitions := builtinFixture()
			change(&definitions[0])
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			if err := service.SetBuiltinMCPs(definitions); !errors.Is(err, assetlibrary.ErrInvalid) {
				t.Fatalf("SetBuiltinMCPs = %v", err)
			}
		})
	}
	underscored := builtinFixture()[0]
	underscored.DisplayName = "business_tools"
	if asset, err := assetlibrary.BuiltinMCPAsset(underscored); err != nil || asset.DisplayName != "business_tools" {
		t.Fatalf("assetlibrary.BuiltinMCPAsset(underscored) = %#v, %v", asset, err)
	}
}

func TestBuiltinMCPDoesNotChangeOrdinaryMCPDrafts(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err := service.SetBuiltinMCPs(builtinFixture()); err != nil {
		t.Fatal(err)
	}
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a",
		Kind: assetlibrary.KindMCP, Name: "ordinary-tools", DisplayName: "Ordinary Tools",
		Content: []byte(`{"mcpServers":{"ordinary-tools":{"url":"https://mcp.example.test/one"}}}`),
	})
	if err != nil || created.Builtin {
		t.Fatalf("ordinary Create = %#v, %v", created, err)
	}
	changed, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{
		AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision,
		Content: []byte(`{"mcpServers":{"ordinary-tools":{"url":"https://mcp.example.test/two"}}}`),
	})
	if err != nil || changed.Draft == nil || changed.Revision != 2 {
		t.Fatalf("ordinary SaveDraft = %#v, %v", changed, err)
	}
	forged := []byte(`{"mcpServers":{"ordinary-tools":{"type":"builtin_mcp","url":"","auth":{"type":"none"},"allowedTools":["forged"]}}}`)
	if _, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: changed.Revision, Content: forged}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("forged SaveDraft = %v", err)
	}
}

func TestBuiltinMCPSemverLatest(t *testing.T) {
	remote := &api.Source{Type: "remote_mcp", URL: "https://mcp.example.test/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}}
	definition := builtinFixture()[0]
	definition.Releases = []assetlibrary.BuiltinMCPRelease{
		{Version: "1.0.0-rc.10", AllowedTools: []string{"tool"}, Source: remote},
		{Version: "1.0.0-rc.2", AllowedTools: []string{"tool"}, Source: remote},
		{Version: "1.0.0", AllowedTools: []string{"tool"}, Source: remote},
	}
	asset, err := assetlibrary.BuiltinMCPAsset(definition)
	if err != nil || asset.LatestVersion != "1.0.0" || asset.Releases[0].Version != "1.0.0-rc.2" || asset.Releases[1].Version != "1.0.0-rc.10" {
		t.Fatalf("semver ordering = %#v, %v", asset.Releases, err)
	}
}
