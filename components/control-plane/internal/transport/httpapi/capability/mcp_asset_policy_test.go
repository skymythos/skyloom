package capabilityhttp

import (
	"net/http"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestMCPAssetPolicyHTTPContract(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := iam.Principal{
		SubjectID:    "owner",
		WorkspaceIDs: []string{"ws-a"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-a", Role: iam.WorkspaceMember}},
	}
	stranger := iam.Principal{
		SubjectID:    "stranger",
		WorkspaceIDs: []string{"ws-b"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-b", Role: iam.WorkspaceMember}},
	}
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}

	asset, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{
		WorkspaceID: "ws-a",
		Kind:        assetlibrary.KindMCP,
		Name:        "workspace-mcp",
		DisplayName: "Workspace MCP",
		Content:     []byte(`{"mcpServers":{"workspace":{"url":"https://mcp.example.test/mcp"}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	const builtinID = "12a6b6e4-2c13-4c8d-9d21-1f8e7d6c5b4a"
	source := &api.Source{Type: "remote_mcp", URL: "https://official.example.test/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}}
	if err := service.SetBuiltinMCPs([]assetlibrary.BuiltinMCPDefinition{{
		ID:          builtinID,
		Name:        "official-mcp",
		DisplayName: "official-mcp",
		Releases:    []assetlibrary.BuiltinMCPRelease{{Version: "1.0.0", Description: "Official", AllowedTools: []string{"read", "write"}, Source: source}},
	}}); err != nil {
		t.Fatal(err)
	}

	handler := New(Config{Marketplace: service})
	getPath := "/api/v1/marketplace/mcp-asset-policy-get"
	savePath := "/api/v1/marketplace/mcp-asset-policy-save"

	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, getPath+"?assetId="+asset.ID, "", iam.Principal{}, ""), 401, "auth.unauthenticated")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, getPath, "", owner, ""), 400, "http.invalid_request")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, getPath+"?assetId=00000000-0000-0000-0000-000000000000", "", owner, ""), 404, "marketplace.asset.not_found")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, getPath+"?assetId="+asset.ID, "", stranger, ""), 403, "auth.forbidden")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, getPath+"?assetId="+asset.ID, "", owner, "wrong"), 405, "request.method_not_allowed")

	initial := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, getPath+"?assetId="+asset.ID, "", owner, ""), 200, "ok")
	if initial.Data.(map[string]any)["enabled"] != true || initial.Data.(map[string]any)["revision"] != float64(0) {
		t.Fatalf("unexpected initial=%+v", initial.Data)
	}

	body := `{"assetId":"` + asset.ID + `","enabled":true,"defaultPolicy":"ask","toolPolicies":{"read":"allow","drop":"deny"},"expectedRevision":0}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, body, owner, ""), 400, "request.idempotency_key_required")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, body, stranger, "save-stranger"), 403, "auth.forbidden")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, `{"assetId":"`+asset.ID+`","enabled":true,"defaultPolicy":"bad","expectedRevision":0}`, owner, "save-bad"), 400, "http.invalid_request")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, `{"assetId":"`+asset.ID+`","unexpected":1}`, owner, "save-unknown"), 400, "http.invalid_request")

	saved := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, body, owner, "save-ok"), 200, "ok")
	if saved.Data.(map[string]any)["revision"] != float64(1) || saved.Data.(map[string]any)["defaultPolicy"] != "ask" {
		t.Fatalf("unexpected save=%+v", saved.Data)
	}
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, body, owner, "save-stale"), 409, "marketplace.asset.revision_conflict")

	// 内置 MCP：成员禁止写，管理员保存时保留全局启用开关。
	builtinBody := `{"assetId":"` + builtinID + `","enabled":true,"defaultPolicy":"allow","toolPolicies":{"write":"ask"},"expectedRevision":0}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, builtinBody, owner, "save-builtin-member"), 403, "auth.forbidden")
	savedBuiltin := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, builtinBody, admin, "save-builtin-admin"), 200, "ok")
	if savedBuiltin.Data.(map[string]any)["builtin"] != true || savedBuiltin.Data.(map[string]any)["enabled"] != false {
		t.Fatalf("unexpected builtin save=%+v", savedBuiltin.Data)
	}
}

func TestMCPAssetPolicyHTTPUnavailable(t *testing.T) {
	owner := iam.Principal{SubjectID: "owner"}
	handler := New(Config{})
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/mcp-asset-policy-get?assetId=a", "", owner, ""), 503, "marketplace.asset.unavailable")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/mcp-asset-policy-save", `{}`, owner, "save"), 503, "marketplace.asset.unavailable")
}
