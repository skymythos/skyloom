package assetlibrary_test

import (
	"errors"
	"reflect"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestBuiltinRemoteMCPFreezesSourceAndUsesExistingAuthorization(t *testing.T) {
	definitions := builtinFixture()
	source := &api.Source{Type: "remote_mcp", URL: "https://mcp.example.test/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}}
	definitions[0].Name, definitions[0].DisplayName = "remote-tools", "remote-tools"
	definitions[0].Releases = []assetlibrary.BuiltinMCPRelease{{Version: "2.0.0", AllowedTools: []string{"new_tool"}, Source: source}}
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err := service.SetBuiltinMCPs(definitions); err != nil {
		t.Fatal(err)
	}
	enableBuiltinPolicy(t, service, definitions[0].ID)
	owner := principal("member", "workspace-a", iam.WorkspaceMember)
	ref := automation.CapabilityRef{Kind: "mcp", AssetID: definitions[0].ID, Version: "2.0.0"}
	first, err := service.ResolveCapability(t.Context(), owner, "workspace-a", ref)
	if err != nil || first.MCP == nil || first.MCP.Source.Type != "remote_mcp" || first.MCP.URL != source.URL || !reflect.DeepEqual(first.MCP.Source.AllowedTools, []string{"new_tool"}) {
		t.Fatalf("remote preset = %+v, %v", first, err)
	}
	source.URL = "https://changed.example.test/mcp"
	again, err := service.ResolveCapability(t.Context(), owner, "workspace-a", ref)
	if err != nil || !reflect.DeepEqual(first, again) {
		t.Fatalf("registered source changed = %+v, %v", again, err)
	}
	if _, err := service.ResolveCapability(t.Context(), owner, "workspace-b", ref); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("cross-workspace resolve = %v", err)
	}
	if _, err := service.ResolveCapability(t.Context(), owner, "workspace-a", automation.CapabilityRef{Kind: "mcp", AssetID: ref.AssetID, Version: "3.0.0"}); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("unpublished release = %v", err)
	}
	if _, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: ref.AssetID, Scope: assetlibrary.ScopePublic, Content: []byte(`{}`)}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("edit remote preset = %v", err)
	}
}

func TestBuiltinRemoteMCPStillValidatesSource(t *testing.T) {
	for _, source := range []api.Source{
		{Type: "remote_mcp", URL: "http://127.0.0.1/mcp", Auth: api.Authentication{Type: "none"}},
		{Type: "remote_mcp", URL: "https://mcp.example.test", Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientSecret: "plaintext-secret"}}},
		{Type: "builtin_mcp", URL: "https://mcp.example.test", Auth: api.Authentication{Type: "none"}},
	} {
		definitions := builtinFixture()
		definitions[0].Releases[0].Source = &source
		service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
		if err := service.SetBuiltinMCPs(definitions); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("invalid source accepted: %+v, %v", source, err)
		}
	}
}
