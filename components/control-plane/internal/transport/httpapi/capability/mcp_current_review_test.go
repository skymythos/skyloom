package capabilityhttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type reviewCurrentMCPConfiguration struct {
	gatewayMCPConfiguration
	requests []environmentconfig.ResolveRequest
}

func (c *reviewCurrentMCPConfiguration) ResolveForUse(ctx context.Context, principal iam.Principal, request environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	c.requests = append(c.requests, request)
	return c.gatewayMCPConfiguration.ResolveForUse(ctx, principal, request)
}

func reviewCurrentMCPHTTPFixture(t *testing.T, source string, client *mcpgateway.Client) (*Handler, iam.Principal, string, *reviewCurrentMCPConfiguration) {
	t.Helper()
	owner := marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember)
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	created, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "current-tools", DisplayName: "Current Tools", WorkspaceID: "workspace-a", Content: []byte(strings.ReplaceAll(source, "latest.example.test", "first.example.test"))})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := marketplace.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(source), ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	configuration := &reviewCurrentMCPConfiguration{gatewayMCPConfiguration: gatewayMCPConfiguration{client: client, content: source}}
	handler := New(Config{Marketplace: marketplace, MCPConfiguration: configuration})
	body := `{"assetId":"` + saved.ID + `","workspaceId":"workspace-a","version":"current","environmentId":"default"}`
	return handler, owner, body, configuration
}

func TestResourceReviewMCPHTTPCurrentSelectsLatestRemoteRelease(t *testing.T) {
	bindings := make(chan api.BindingRequest, 2)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var binding api.BindingRequest
		if err := json.NewDecoder(r.Body).Decode(&binding); err != nil {
			t.Error(err)
		}
		bindings <- binding
		switch r.URL.Path {
		case "/v1/bindings":
			_ = json.NewEncoder(w).Encode(api.Prepared{ConnectionID: strings.Repeat("a", 64), URL: server.URL + "/mcp/" + strings.Repeat("a", 64), Headers: map[string]string{"Authorization": "Bearer lease"}, AuthStatus: "authorized"})
		case "/v1/tool-catalog":
			_ = json.NewEncoder(w).Encode(api.ToolCatalog{ConnectionID: "connection", Tools: []api.Tool{}, AuthStatus: "authorized"})
		default:
			t.Errorf("unexpected Gateway path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	client, _ := mcpgateway.New(server.URL, "service-token")
	source := `{"mcpServers":{"tools":{"type":"remote_mcp","url":"https://latest.example.test/mcp","auth":{"type":"none"}}}}`
	handler, owner, body, configuration := reviewCurrentMCPHTTPFixture(t, source, client)
	for _, endpoint := range []http.Handler{handler, http.HandlerFunc(handler.MCPToolCatalog)} {
		result := serveCapability(endpoint, http.MethodPost, "/api/v1/marketplace/mcp-connection-status", body, owner, "current-status")
		if result.Code != http.StatusOK {
			t.Fatalf("current remote management status=%d body=%s", result.Code, result.Body)
		}
		binding := <-bindings
		if binding.OwnerUserID != owner.SubjectID || binding.WorkspaceID != "workspace-a" || binding.Version != "current" || binding.Source.URL != "https://latest.example.test/mcp" {
			t.Fatalf("current management lost source or personal identity: %#v", binding)
		}
	}
	if len(configuration.requests) != 2 {
		t.Fatalf("configuration resolutions = %d, want 2", len(configuration.requests))
	}
	for _, request := range configuration.requests {
		if request.ArtifactVersion != "current" || request.TemplateVersion != "current" || request.WorkspaceID != "workspace-a" {
			t.Fatalf("configuration lost current identity: %#v", request)
		}
	}
}

func TestResourceReviewMCPHTTPCurrentLocalReleaseNeverResolvesCredentials(t *testing.T) {
	source := `{"mcpServers":{"tools":{"type":"local_mcp","command":"npx","args":["-y","server"],"auth":{"type":"none"}}}}`
	handler, owner, body, configuration := reviewCurrentMCPHTTPFixture(t, source, nil)
	for _, endpoint := range []http.Handler{handler, http.HandlerFunc(handler.MCPToolCatalog)} {
		result := serveCapability(endpoint, http.MethodPost, "/api/v1/marketplace/mcp-connection-status", body, owner, "current-local")
		if result.Code != http.StatusUnprocessableEntity || !strings.Contains(result.Body.String(), "local_discovery_unsupported") {
			t.Fatalf("current local source entered remote management: %d %s", result.Code, result.Body)
		}
	}
	if len(configuration.requests) != 0 {
		t.Fatalf("local current resolved credentials %d times", len(configuration.requests))
	}
}
