package capabilityhttp

import (
	"net/http"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestBuiltinMCPPolicyHTTPAdminAndCommandContract(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	const assetID = "f9e6e7e2-07db-4b15-a2b4-80228b76d93a"
	source := &api.Source{Type: "remote_mcp", URL: "https://mcp.example.test/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}}
	err := service.SetBuiltinMCPs([]assetlibrary.BuiltinMCPDefinition{{ID: assetID, Name: "official-remote", DisplayName: "official-remote", Releases: []assetlibrary.BuiltinMCPRelease{{Version: "1.0.0", Description: "Remote tools", AllowedTools: []string{"read", "write"}, Source: source}}}})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Marketplace: service})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	member := iam.Principal{SubjectID: "member"}
	listPath := "/api/v1/marketplace/builtin-mcp-policy-list"
	savePath := "/api/v1/marketplace/builtin-mcp-policy-save"
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, listPath, "", iam.Principal{}, ""), 401, "auth.unauthenticated")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, listPath, "", member, ""), 403, "auth.forbidden")
	initial := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, listPath, "", admin, ""), 200, "ok")
	items := initial.Data.(map[string]any)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["enabled"] != false {
		t.Fatalf("initial=%+v", initial.Data)
	}
	body := `{"assetId":"` + assetID + `","enabled":true,"allowedTools":["read"],"expectedRevision":0}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, body, admin, ""), 400, "request.idempotency_key_required")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, body, member, "save"), 403, "auth.forbidden")
	saved := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, body, admin, "save"), 200, "ok")
	if saved.Data.(map[string]any)["revision"] != float64(1) {
		t.Fatalf("save=%+v", saved.Data)
	}
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, body, admin, "stale"), 409, "marketplace.asset.revision_conflict")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, `{"assetId":"`+assetID+`","allowedTools":["unknown"],"expectedRevision":1}`, admin, "invalid"), 400, "http.invalid_request")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, `{"assetId":"`+assetID+`","unexpected":1}`, admin, "unknown"), 400, "http.invalid_request")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, listPath+"?unexpected=1", "", admin, ""), 400, "http.invalid_request")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, listPath, "", admin, "wrong"), 405, "request.method_not_allowed")
}

func TestBuiltinMCPPolicyHTTPUnavailable(t *testing.T) {
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	handler := New(Config{})
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/builtin-mcp-policy-list", "", admin, ""), 503, "marketplace.asset.unavailable")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/builtin-mcp-policy-save", `{}`, admin, "save"), 503, "marketplace.asset.unavailable")
}
