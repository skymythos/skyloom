package capabilityhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestMCPPreviewRequiresWorkspaceAndNeverResolvesSavedBinding(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var q api.PreviewRequest
		if r.URL.Path != "/v1/preview" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Source.Headers["X-Key"] != "transient-secret" {
			t.Error("invalid stateless preview request")
		}
		_ = json.NewEncoder(w).Encode(api.Preview{Tools: []api.Tool{}})
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "token")
	h := New(Config{MCPConfiguration: gatewayMCPConfiguration{client: client}})
	owner := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}
	body := `{"workspaceId":"ws","source":{"type":"remote_mcp","url":"https://api.test/mcp","headers":{"X-Key":"transient-secret"},"auth":{"type":"header"}}}`
	result := serveCapability(http.HandlerFunc(h.MCPPreview), "POST", "/", body, owner, "id")
	if result.Code != 200 || calls != 1 || strings.Contains(result.Body.String(), "secret") {
		t.Fatalf("status=%d calls=%d body=%s", result.Code, calls, result.Body)
	}
	for _, test := range []struct {
		body      string
		principal iam.Principal
		status    int
	}{
		{body, iam.Principal{}, 401},
		{strings.Replace(body, `"ws"`, `"other"`, 1), owner, 403},
		{strings.Replace(body, `"ws"`, `""`, 1), owner, 400},
		{strings.Replace(body, `"remote_mcp"`, `"local_mcp"`, 1), owner, 422},
		{strings.Replace(body, `"header"`, `"oauth"`, 1), owner, 400},
	} {
		result = serveCapability(http.HandlerFunc(h.MCPPreview), "POST", "/", test.body, test.principal, "id")
		if result.Code != test.status || calls != 1 {
			t.Fatalf("status=%d want=%d calls=%d", result.Code, test.status, calls)
		}
	}
}

// TestMCPPreviewForwardsQueryCredentialsWithoutEcho 验证未保存的 query 认证定义可预览，
// 网关收到查询凭据，且响应不回显凭据。
func TestMCPPreviewForwardsQueryCredentialsWithoutEcho(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var q api.PreviewRequest
		if r.URL.Path != "/v1/preview" || json.NewDecoder(r.Body).Decode(&q) != nil ||
			q.Source.Auth.Type != "query" || q.Source.Query["api_key"] != "transient-secret" {
			t.Error("invalid query preview request")
		}
		_ = json.NewEncoder(w).Encode(api.Preview{Tools: []api.Tool{}})
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "token")
	h := New(Config{MCPConfiguration: gatewayMCPConfiguration{client: client}})
	owner := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}
	body := `{"workspaceId":"ws","source":{"type":"remote_mcp","url":"https://api.test/mcp","auth":{"type":"query"},"query":{"api_key":"transient-secret"}}}`
	result := serveCapability(http.HandlerFunc(h.MCPPreview), "POST", "/", body, owner, "id")
	if result.Code != 200 || calls != 1 || strings.Contains(result.Body.String(), "transient-secret") {
		t.Fatalf("status=%d calls=%d body=%s", result.Code, calls, result.Body)
	}
}

func TestMCPToolManagementPinsIdentityAndPublishedVersion(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var binding api.BindingRequest
		if r.URL.Path == "/v1/tool-policy" {
			var q api.ToolPolicyRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.AllowedTools == nil {
				t.Error("missing explicit selection")
			}
			binding = q.Binding
			_ = json.NewEncoder(w).Encode(api.ToolPolicy{ConnectionID: "conn", AuthStatus: "authorized", AllowedTools: q.AllowedTools})
		} else {
			if r.URL.Path != "/v1/tool-catalog" || json.NewDecoder(r.Body).Decode(&binding) != nil {
				t.Error("invalid catalog request")
			}
			_ = json.NewEncoder(w).Encode(api.ToolCatalog{ConnectionID: "conn", Tools: []api.Tool{}, AllowedTools: nil})
		}
		if binding.OwnerUserID != "alice" || binding.WorkspaceID != "workspace-a" || binding.Version != "1.0.0" || binding.CredentialRevisions["artifact.MCP_TOKEN"] != 8 {
			t.Error("binding identity or credential revision changed")
		}
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "token")
	h, owner, body := gatewayMarketFixture(t, client)
	for _, handler := range []http.HandlerFunc{h.MCPToolCatalog, h.MCPToolPolicySave} {
		request := strings.TrimSuffix(body, "}") + `,"allowedTools":[]}`
		result := serveCapability(handler, "POST", "/", request, owner, "id")
		if result.Code != 200 {
			t.Fatalf("management failed: %d %s", result.Code, result.Body)
		}
		assertMCPManagementBoundary(t, handler, request, owner)
	}
	if calls != 2 {
		t.Fatalf("unauthorized requests reached gateway: %d", calls)
	}
}

func assertMCPManagementBoundary(t *testing.T, handler http.Handler, body string, owner iam.Principal) {
	t.Helper()
	for _, test := range []struct {
		body      string
		principal iam.Principal
	}{
		{body, iam.Principal{SubjectID: "bob", WorkspaceIDs: []string{"workspace-b"}}},
		{strings.Replace(body, `"1.0.0"`, `"draft"`, 1), owner},
		{strings.Replace(body, `"workspace-a"`, `"other"`, 1), owner},
		{strings.TrimSuffix(body, "}") + `,"ownerUserId":"bob"}`, owner},
	} {
		result := serveCapability(handler, "POST", "/", test.body, test.principal, "id")
		if result.Code < 400 {
			t.Fatalf("accepted unauthorized body=%s", test.body)
		}
	}
}

func TestMCPToolPolicyRequiresExplicitArrayAndReportsFailures(t *testing.T) {
	h, owner, body := gatewayMarketFixture(t, nil)
	for _, suffix := range []string{"", `,"allowedTools":null`} {
		result := serveCapability(http.HandlerFunc(h.MCPToolPolicySave), "POST", "/", strings.TrimSuffix(body, "}")+suffix+"}", owner, "id")
		if result.Code != 400 {
			t.Fatalf("missing array status=%d", result.Code)
		}
	}
	if result := serveCapability(http.HandlerFunc(h.MCPToolCatalog), "POST", "/", body, owner, "id"); result.Code != 503 {
		t.Fatalf("unavailable gateway status=%d", result.Code)
	}
}

func TestMCPLocalReleaseNeverCallsGateway(t *testing.T) {
	h, owner, _ := gatewayMarketFixture(t, nil)
	created, err := h.config.Marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "local", DisplayName: "Local", Content: json.RawMessage(`{"mcpServers":{"local":{"type":"local_mcp","command":"npx","args":["-y","server"],"auth":{"type":"none"}}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	asset, err := h.config.Marketplace.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "local", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"assetId":"` + asset.ID + `","workspaceId":"workspace-a","version":"1.0.0","environmentId":"dev","allowedTools":[]}`
	for _, handler := range []http.HandlerFunc{h.MCPToolCatalog, h.MCPToolPolicySave} {
		result := serveCapability(handler, "POST", "/", body, owner, "id")
		if result.Code != 422 || !strings.Contains(result.Body.String(), "local_discovery_unsupported") {
			t.Fatalf("local status=%d body=%s", result.Code, result.Body)
		}
	}
	body = strings.Replace(body, `,"allowedTools":[]`, "", 1)
	for _, operation := range []string{"mcp-discover", "mcp-connection-status", "mcp-oauth-begin", "mcp-oauth-revoke"} {
		result := serveCapability(h, "POST", apiPrefix+"marketplace/"+operation, body, owner, "id")
		if result.Code != 422 || !strings.Contains(result.Body.String(), "local_discovery_unsupported") {
			t.Fatalf("%s local status=%d body=%s", operation, result.Code, result.Body)
		}
	}
}

func TestMCPPreviewCompilesLiteralAndRefusesUnboundEnvironment(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var q api.PreviewRequest
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.Source.ParameterBindings != nil || q.Source.Headers["X-Fixed"] != "{{env.LITERAL_TEXT}}" {
			t.Error("literal was interpreted or typed metadata reached upstream")
		}
		_ = json.NewEncoder(w).Encode(api.Preview{Tools: []api.Tool{}})
	}))
	defer upstream.Close()
	client, _ := mcpgateway.New(upstream.URL, "token")
	handler := New(Config{MCPConfiguration: gatewayMCPConfiguration{client: client}})
	owner := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}
	raw := `{"workspaceId":"ws","source":{"type":"remote_mcp","url":"https://example.test/mcp","auth":{"type":"header"},"parameterBindings":{"headers":{"X-Fixed":{"kind":"literal","value":"{{env.LITERAL_TEXT}}"}}}}}`
	result := serveCapability(http.HandlerFunc(handler.MCPPreview), "POST", "/", raw, owner, "id")
	if result.Code != 200 || calls != 1 {
		t.Fatalf("literal preview %d calls=%d", result.Code, calls)
	}
	ref := strings.Replace(raw, `"kind":"literal","value":"{{env.LITERAL_TEXT}}"`, `"kind":"envRef","key":"TOOLS_KEY"`, 1)
	result = serveCapability(http.HandlerFunc(handler.MCPPreview), "POST", "/", ref, owner, "id")
	if result.Code != 422 || calls != 1 {
		t.Fatalf("unbound reference sent upstream: %d calls=%d", result.Code, calls)
	}
}
