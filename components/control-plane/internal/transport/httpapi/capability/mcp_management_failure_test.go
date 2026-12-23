package capabilityhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestMCPManagementUpstreamFailuresAreRedacted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(502)
		_ = json.NewEncoder(w).Encode(api.Fault{Code: "upstream_unavailable", Info: "credential-secret"})
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "token")
	h, owner, body := gatewayMarketFixture(t, client)
	preview := `{"workspaceId":"workspace-a","source":{"type":"remote_mcp","url":"https://api.test/mcp","auth":{"type":"none"}}}`
	for _, test := range []struct {
		handler http.HandlerFunc
		body    string
	}{
		{h.MCPPreview, preview}, {h.MCPToolCatalog, body}, {h.MCPToolPolicySave, strings.TrimSuffix(body, "}") + `,"allowedTools":[]}`},
	} {
		result := serveCapability(test.handler, "POST", "/", test.body, owner, "id")
		if result.Code != 502 || !strings.Contains(result.Body.String(), "marketplace.mcp.upstream_unavailable") || strings.Contains(result.Body.String(), "credential-secret") {
			t.Fatalf("unsafe failure status=%d body=%s", result.Code, result.Body)
		}
		if result = serveCapability(test.handler, "POST", "/", "{", owner, "id"); result.Code != 400 {
			t.Fatalf("invalid body accepted: %d", result.Code)
		}
	}
	h.config.MCPConfiguration = gatewayMCPConfiguration{}
	if result := serveCapability(http.HandlerFunc(h.MCPPreview), "POST", "/", preview, owner, "id"); result.Code != 503 {
		t.Fatalf("unavailable preview status=%d", result.Code)
	}
}

func TestMCPStatusExposesCallbackAndSecretPresenceOnly(t *testing.T) {
	h := New(Config{MCPPublicBaseURL: "https://fusion.test"})
	w := httptest.NewRecorder()
	source := api.Source{Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientSecret: "personal-raw-secret"}}}
	h.mcpConnectionStatus(w, httptest.NewRequest("POST", "/", nil), api.Prepared{ConnectionID: "c", AuthStatus: "authorized", Headers: map[string]string{"Authorization": "lease-secret"}}, source)
	body := w.Body.String()
	if !strings.Contains(body, `"personalSecretConfigured":true`) || !strings.Contains(body, `"callbackUrl":"https://fusion.test/api/v1/marketplace/mcp-oauth-callback"`) || strings.Contains(body, "personal-raw-secret") || strings.Contains(body, "lease-secret") {
		t.Fatal("unsafe status response", body)
	}
}
