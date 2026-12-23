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
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type declarationMCPConfiguration struct {
	recordingMCPConfiguration
	client *mcpgateway.Client
}

func (c *declarationMCPConfiguration) MCPGateway() *mcpgateway.Client { return c.client }

func openAPIDiscoveryFixture(t *testing.T, source string, client *mcpgateway.Client) (*Handler, iam.Principal, string, *declarationMCPConfiguration) {
	t.Helper()
	owner := marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember)
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	asset, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "openapi-tools", DisplayName: "OpenAPI Tools", WorkspaceID: "workspace-a", Content: []byte(source)})
	if err != nil {
		t.Fatal(err)
	}
	configuration := &declarationMCPConfiguration{recordingMCPConfiguration: recordingMCPConfiguration{err: environmentconfig.ErrMissingKeys}, client: client}
	handler := New(Config{Marketplace: marketplace, MCPConfiguration: configuration})
	body := `{"assetId":"` + asset.ID + `","workspaceId":"workspace-a","version":"current","environmentId":"default"}`
	return handler, owner, body, configuration
}

func TestOpenAPIDiscoverySkipsPersonalParametersForAllAuthenticationModes(t *testing.T) {
	for _, auth := range []string{"none", "header", "query", "oauth"} {
		t.Run(auth, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var q api.PreviewRequest
				if r.URL.Path != "/v1/openapi-tools" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Source.Auth.Type != auth || q.Source.Document == "" {
					t.Error("declarations did not use the saved source")
				}
				_ = json.NewEncoder(w).Encode(api.Preview{Tools: []api.Tool{{Name: "get_weather", InputSchema: json.RawMessage(`{"type":"object"}`)}}})
			}))
			defer server.Close()
			client, _ := mcpgateway.New(server.URL, "service-token")
			source := openAPISourceJSON(t, auth)
			handler, owner, body, configuration := openAPIDiscoveryFixture(t, source, client)
			result := serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, owner, "discover")
			if result.Code != 200 || !strings.Contains(result.Body.String(), `"get_weather"`) || len(configuration.requests) != 0 || calls != 1 {
				t.Fatalf("status=%d body=%s resolutions=%d calls=%d", result.Code, result.Body, len(configuration.requests), calls)
			}
			if strings.Contains(result.Body.String(), "MCP_API_KEY") || strings.Contains(result.Body.String(), "CLIENT_SECRET") {
				t.Fatal("credential reference escaped in declarations")
			}
			for _, invalid := range []string{strings.Replace(body, `"workspace-a"`, `"foreign"`, 1), strings.Replace(body, `"current"`, `"missing-version"`, 1)} {
				if denied := serveCapability(handler, http.MethodPost, mcpDiscoveryPath, invalid, owner, "denied"); denied.Code != 400 || calls != 1 {
					t.Fatal("declaration path bypassed release authorization", denied.Code)
				}
			}
		})
	}
}

func openAPISourceJSON(t *testing.T, auth string) string {
	t.Helper()
	source := api.Source{Type: "openapi", URL: "https://api.example.test", Document: `{"openapi":"3.1.0","info":{"title":"Weather","version":"1"},"paths":{}}`, Auth: api.Authentication{Type: auth}}
	if auth == "header" {
		source.Headers = map[string]string{"X-API-Key": "{{artifact.MCP_API_KEY}}"}
	}
	if auth == "query" {
		source.Query = map[string]string{"api_key": "{{artifact.MCP_API_KEY}}"}
	}
	if auth == "oauth" {
		source.Auth.OAuth = &api.OAuthConfig{ClientID: "{{artifact.CLIENT_ID}}", ClientSecret: "{{artifact.CLIENT_SECRET}}"}
	}
	raw, err := json.Marshal(mcpgateway.Definition{Servers: map[string]api.Source{"openapi-tools": source}})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestOpenAPIDiscoveryPinsReleaseAndReportsGatewayFailures(t *testing.T) {
	requests := []api.PreviewRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q api.PreviewRequest
		_ = json.NewDecoder(r.Body).Decode(&q)
		requests = append(requests, q)
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(api.Fault{Code: "upstream_timeout", Info: "private-provider-secret"})
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "service-token")
	handler, owner, body, configuration := openAPIDiscoveryFixture(t, openAPISourceJSON(t, "none"), client)
	var input mcpConnectionRequest
	_ = json.Unmarshal([]byte(body), &input)
	asset, _ := handler.config.Marketplace.Get(t.Context(), owner, input.AssetID)
	_, err := handler.config.Marketplace.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: asset.ID, Scope: asset.Scope, ExpectedRevision: asset.Revision, Content: []byte(strings.Replace(openAPISourceJSON(t, "none"), "Weather", "Updated Weather", 1))})
	if err != nil {
		t.Fatal(err)
	}
	body = strings.Replace(body, `"current"`, `"`+asset.LatestVersion+`"`, 1)
	result := serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, owner, "pinned")
	if result.Code != 502 || !strings.Contains(result.Body.String(), "marketplace.mcp.upstream_timeout") || strings.Contains(result.Body.String(), "private-provider-secret") || len(configuration.requests) != 0 || len(requests) != 1 || strings.Contains(requests[0].Source.Document, "Updated Weather") {
		t.Fatalf("release or error lost: %d %s requests=%+v", result.Code, result.Body, requests)
	}
	configuration.client = nil
	result = serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, owner, "unavailable")
	if result.Code != 503 || len(configuration.requests) != 0 {
		t.Fatal("unavailable declarations resolved personal credentials", result.Code)
	}
}
