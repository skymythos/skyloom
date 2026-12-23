package assetlibrary_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func TestMCPContentRequiresPinnedRemoteHTTPSAndSecretHeaderTemplates(t *testing.T) {
	valid := []byte(`{"mcpServers":{"github":{"url":"https://mcp.example.test/api","headers":{"Authorization":"Bearer {{artifact.API_TOKEN}}","X-Tenant":"docs"}}}}`)
	keys, err := assetlibrary.MCPArtifactKeys(valid)
	if err != nil || len(keys) != 1 || keys[0] != "API_TOKEN" {
		t.Fatalf("keys=%v err=%v", keys, err)
	}
	withDescription := []byte(`{"description":"Search issues for triage","mcpServers":{"github":{"url":"https://mcp.example.test/api","headers":{"Authorization":"Bearer {{artifact.API_TOKEN}}"}}}}`)
	keys, err = assetlibrary.MCPArtifactKeys(withDescription)
	if err != nil || len(keys) != 1 || keys[0] != "API_TOKEN" {
		t.Fatalf("described MCP keys=%v err=%v", keys, err)
	}
	invalid := []string{
		`{"mcpServers":{"x":{"url":"http://mcp.example.test"}}}`,
		`{"mcpServers":{"x":{"url":"https://{{artifact.HOST}}/mcp"}}}`,
		`{"mcpServers":{"x":{"url":"https://mcp.example.test","headers":{"Authorization":"Bearer literal"}}}}`,
		`{"mcpServers":{"x":{"url":"https://mcp.example.test","env":{"TOKEN":"{{artifact.TOKEN}}"}}}}`,
		`{"mcpServers":{"x":{"url":"https://mcp.example.test","headers":{"Authorization":"{{artifact.A}}","authorization":"{{artifact.B}}"}}}}`,
		`{"description":"{{artifact.TOKEN}}","mcpServers":{"x":{"url":"https://mcp.example.test"}}}`,
		`{"description":"tools","mcpServers":{"x":{"url":"https://mcp.example.test"}},"unknown":true}`,
	}
	for _, raw := range invalid {
		if _, _, err = assetlibrary.NormalizeContent(assetlibrary.KindMCP, []byte(raw), mcpendpoint.Policy{}); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("accepted %s: %v", raw, err)
		}
	}
}

func TestMCPQueryAuthenticationUsesExactArtifactReferences(t *testing.T) {
	valid := []byte(`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"api_key":"{{artifact.API_KEY}}","tenant":"{{artifact.TENANT}}"}}}}`)
	keys, err := assetlibrary.MCPArtifactKeys(valid)
	if err != nil || len(keys) != 2 || keys[0] != "API_KEY" || keys[1] != "TENANT" {
		t.Fatalf("keys=%v err=%v", keys, err)
	}
	longName := strings.Repeat("a", 129)
	tooMany := strings.Builder{}
	tooMany.WriteString(`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{`)
	for index := range 65 {
		if index > 0 {
			tooMany.WriteString(",")
		}
		_, _ = tooMany.WriteString(`"k` + strconv.Itoa(index) + `":"{{artifact.KEY}}"`)
	}
	tooMany.WriteString(`}}}}`)
	invalid := []string{
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"api_key":"literal-secret"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"api_key":"prefix-{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"api_key":"{{platform.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"header"},"headers":{"X-Key":"{{artifact.API_KEY}}"},"query":{"api_key":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"none"},"query":{"api_key":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"bad name":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"bad&name":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"bad=name":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"bad?name":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"bad#name":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"bad{name}":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"` + longName + `":"{{artifact.API_KEY}}"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"api_key":"{{artifact.API_KEY}}` + "\r\n" + `"}}}}`,
		`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"query"},"query":{"api_key":"` + strings.Repeat("a", 8193) + `"}}}}`,
		tooMany.String(),
	}
	for _, raw := range invalid {
		if err := assetlibrary.ValidateMCPContent([]byte(raw), mcpendpoint.Policy{}); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("accepted %s: %v", raw, err)
		}
	}
}

func TestPublishMCPAtomicallySelectsInitialScope(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	admin.Roles = append(admin.Roles, identity.RoleSystemAdmin)
	created, err := service.Create(t.Context(), admin, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopePublic, Name: "remote-tools", DisplayName: "Remote Tools", Content: []byte(`{"description":"Find remote tools for issue triage","mcpServers":{"remote-tools":{"url":"https://mcp.example.test","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if created.Draft == nil || !strings.Contains(string(created.Draft.Content), `"description":"Find remote tools for issue triage"`) {
		t.Fatalf("created draft content=%#v", created.Draft)
	}
	published, err := service.Publish(t.Context(), admin, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopePublic, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if published.Scope != assetlibrary.ScopePublic || published.OriginWorkspaceID != "workspace-a" || published.MaintenanceWorkspaceID != "workspace-a" || len(published.Releases) != 1 || published.Releases[0].Scope != assetlibrary.ScopePublic {
		t.Fatalf("published=%#v", published)
	}
	if !strings.Contains(string(published.Releases[0].Content), `"description":"Find remote tools for issue triage"`) {
		t.Fatalf("published release content=%s", published.Releases[0].Content)
	}
	member := principal("member", "workspace-a", identity.WorkspaceMember)
	other, _ := service.Create(t.Context(), member, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "member-tools", DisplayName: "Member Tools", Content: []byte(`{"mcpServers":{"member-tools":{"url":"https://mcp.example.test"}}}`)})
	if _, err = service.Publish(t.Context(), member, assetlibrary.PublishRequest{AssetID: other.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: other.Revision}); err != nil {
		t.Fatalf("member publish=%v", err)
	}
	flow, _ := service.Create(t.Context(), admin, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "not-mcp", DisplayName: "Not MCP", Content: []byte(`{"nodes":[]}`)})
	if _, err = service.Publish(t.Context(), admin, assetlibrary.PublishRequest{AssetID: flow.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "invalid route", ExpectedRevision: flow.Revision}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("non-MCP publish=%v", err)
	}
}
