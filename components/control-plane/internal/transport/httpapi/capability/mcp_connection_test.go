package capabilityhttp

import (
	"context"
	"encoding/json"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type gatewayMCPConfiguration struct {
	client  *mcpgateway.Client
	content string
}

func (c gatewayMCPConfiguration) MCPGateway() *mcpgateway.Client { return c.client }
func (c gatewayMCPConfiguration) ResolveForUse(context.Context, iam.Principal, environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	return environmentconfig.UseSnapshot{RenderedContent: []byte(c.content), FrozenValues: []environmentconfig.SecretValue{{ArtifactKind: environmentconfig.ArtifactMCP, Key: "MCP_TOKEN", Revision: 8}}}, nil
}
func gatewayMarketFixture(t *testing.T, client *mcpgateway.Client) (*Handler, iam.Principal, string) {
	t.Helper()
	owner := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	raw := `{"mcpServers":{"tools":{"type":"remote_mcp","url":"https://upstream.example.test/mcp","auth":{"type":"oauth"}}}}`
	created, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "tools", DisplayName: "Tools", Content: []byte(raw)})
	if err != nil {
		t.Fatal(err)
	}
	published, err := marketplace.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Marketplace: marketplace, MCPConfiguration: gatewayMCPConfiguration{client: client, content: raw}, MCPPublicBaseURL: "https://fusion.example.test"})
	body := `{"assetId":"` + published.ID + `","workspaceId":"workspace-a","version":"1.0.0","environmentId":"dev","returnTo":"/w/workspace-a/connectors"}`
	return handler, owner, body
}
func TestMCPPersonalManagementUsesAuthorizedIdentity(t *testing.T) {
	var server *httptest.Server
	var received api.BindingRequest
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer service-token" {
			t.Error("missing service token")
		}
		switch r.URL.Path {
		case "/v1/bindings":
			if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
				t.Error(err)
			}
			if err := json.NewEncoder(w).Encode(api.Prepared{ConnectionID: strings.Repeat("a", 64), URL: server.URL + "/mcp/" + strings.Repeat("a", 64), Headers: map[string]string{"Authorization": "Bearer lease"}, AuthStatus: "authorization_required"}); err != nil {
				t.Error(err)
			}
		case "/v1/oauth/begin":
			var begin api.OAuthBeginRequest
			if err := json.NewDecoder(r.Body).Decode(&begin); err != nil {
				t.Error(err)
			}
			if begin.ConnectionID != strings.Repeat("a", 64) || begin.CallbackURL != "https://fusion.example.test/api/v1/marketplace/mcp-oauth-callback" {
				t.Errorf("begin=%v", begin)
			}
			if err := json.NewEncoder(w).Encode(api.OAuthBegin{URL: "https://auth.example.test/authorize?state=test-state"}); err != nil {
				t.Error(err)
			}
		case "/v1/oauth/revoke":
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "service-token")
	handler, owner, body := gatewayMarketFixture(t, client)
	for _, operation := range []string{"mcp-connection-status", "mcp-oauth-begin", "mcp-oauth-revoke"} {
		recorder := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/"+operation, body, owner, "request-1")
		if recorder.Code != http.StatusOK || strings.Contains(recorder.Body.String(), "lease") {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body)
		}
	}
	if received.OwnerUserID != "alice" || received.WorkspaceID != "workspace-a" || received.EnvironmentID != "dev" || received.Version != "1.0.0" || received.CredentialRevisions["artifact.MCP_TOKEN"] != 8 {
		t.Fatalf("binding=%v", received)
	}
	other := iam.Principal{SubjectID: "bob", WorkspaceIDs: []string{"workspace-a"}}
	if recorder := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/mcp-connection-status", body, other, "request-2"); recorder.Code != http.StatusOK || received.OwnerUserID != "bob" {
		t.Fatalf("member could not resolve their own binding: status=%d owner=%s", recorder.Code, received.OwnerUserID)
	}
}
func TestMCPGatewayDiscoveryAndFailureNeverFallback(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnprocessableEntity)
		if err := json.NewEncoder(w).Encode(api.Fault{Code: "authorization_required", Info: "sensitive-upstream-body"}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "service-token")
	handler, owner, body := gatewayMarketFixture(t, client)
	body = strings.Replace(body, `,"returnTo":"/w/workspace-a/connectors"`, "", 1)
	recorder := serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, owner, "request-1")
	if recorder.Code != 422 || calls != 1 || strings.Contains(recorder.Body.String(), "sensitive") || !strings.Contains(recorder.Body.String(), "marketplace.mcp.authorization_required") {
		t.Fatalf("calls=%d status=%d body=%s", calls, recorder.Code, recorder.Body)
	}
	handler.config.MCPConfiguration = gatewayMCPConfiguration{content: `{"mcpServers":{"tools":{"type":"remote_mcp","url":"https://upstream.example.test"}}}`}
	if recorder = serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, owner, "request-2"); recorder.Code != 503 {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body)
	}
}
func TestMCPCallbackRequiresSingleStateAndLocalReturn(t *testing.T) {
	for _, value := range []string{"https://evil.test", "//evil.test", "/\\evil.test", "/ok\r\nLocation: evil"} {
		if validMCPReturnTo(value) {
			t.Fatalf("accepted %q", value)
		}
	}
	for _, value := range []string{"/", "/w/workspace?tab=mcp"} {
		if !validMCPReturnTo(value) {
			t.Fatalf("rejected %q", value)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var callback api.OAuthCallback
		if err := json.NewDecoder(r.Body).Decode(&callback); err != nil {
			t.Error(err)
		}
		if callback.State == "good" {
			if err := json.NewEncoder(w).Encode(api.OAuthFinished{ReturnTo: "/w/workspace/connectors"}); err != nil {
				t.Error(err)
			}
			return
		}
		w.WriteHeader(400)
		if err := json.NewEncoder(w).Encode(api.Fault{Code: "invalid_request"}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "service-token")
	handler, _, _ := gatewayMarketFixture(t, client)
	for _, test := range []struct {
		query  string
		status int
	}{{"?state=good&code=code", 303}, {"?state=replayed&code=code", 400}, {"?state=one&state=two", 400}, {"?code=code", 400}} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest("GET", "/api/v1/marketplace/mcp-oauth-callback"+test.query, nil)
		request.AddCookie(mcpBrowserTestCookie(request.URL.Query().Get("state")))
		handler.MCPOAuthCallback(recorder, request)
		if recorder.Code != test.status {
			t.Fatalf("query=%s status=%d", test.query, recorder.Code)
		}
	}
}

func TestMCPManagementRejectsInvalidBindingAndReturnPaths(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(api.Prepared{ConnectionID: strings.Repeat("a", 64), URL: server.URL + "/mcp/" + strings.Repeat("a", 64), Headers: map[string]string{"Authorization": "Bearer lease"}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "service-token")
	handler, owner, body := gatewayMarketFixture(t, client)
	for _, test := range []struct{ old, new string }{{`"1.0.0"`, `"missing"`}, {`"workspace-a"`, `"other"`}, {`"dev"`, `""`}, {`"/w/workspace-a/connectors"`, `"//evil.test"`}} {
		recorder := serveCapability(handler, "POST", "/api/v1/marketplace/mcp-oauth-begin", strings.Replace(body, test.old, test.new, 1), owner, "request")
		if recorder.Code == 200 {
			t.Fatalf("accepted invalid body=%s", test.new)
		}
	}
	handler.config.MCPPublicBaseURL = ""
	if recorder := serveCapability(handler, "POST", "/api/v1/marketplace/mcp-oauth-begin", body, owner, "request"); recorder.Code != 503 {
		t.Fatalf("status=%d", recorder.Code)
	}
	handler.config.MCPConfiguration = gatewayMCPConfiguration{}
	if recorder := serveCapability(handler, "POST", "/api/v1/marketplace/mcp-connection-status", body, owner, "request"); recorder.Code != 503 {
		t.Fatalf("status=%d", recorder.Code)
	}
}

func TestMCPConnectionFaultsAreStableAndRedacted(t *testing.T) {
	handler := New(Config{})
	for _, test := range []struct {
		err    error
		status int
	}{
		{environmentconfig.ErrUnavailable, 503}, {environmentconfig.ErrMissingKeys, 422}, {environmentconfig.ErrForbidden, 403}, {assetlibrary.ErrInvalid, 400}, {assetlibrary.ErrForbidden, 403},
		{&mcpgateway.Failure{Code: "authorization_required"}, 422}, {&mcpgateway.Failure{Code: "forbidden"}, 403}, {&mcpgateway.Failure{Code: "invalid_request"}, 400}, {&mcpgateway.Failure{Code: "conflict"}, 409}, {&mcpgateway.Failure{Code: "upstream_unavailable"}, 502},
	} {
		recorder := httptest.NewRecorder()
		handler.mcpConnectionFailure(recorder, httptest.NewRequest("POST", "/", nil), test.err)
		if recorder.Code != test.status {
			t.Fatalf("err=%v status=%d", test.err, recorder.Code)
		}
	}
	for _, test := range []struct {
		release  assetlibrary.Release
		expected bool
	}{
		{assetlibrary.Release{Version: "1", Scope: "self"}, false},
		{assetlibrary.Release{Version: "1", Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace"}, true},
		{assetlibrary.Release{Version: "1", Scope: assetlibrary.ScopePublic}, true},
		{assetlibrary.Release{Version: "1", Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "other"}, false},
	} {
		asset := assetlibrary.Asset{AuthorUserID: "owner", Releases: []assetlibrary.Release{test.release}}
		if actual := mcpReleaseAccessible(asset, mcpConnectionRequest{Version: "1", WorkspaceID: "workspace"}); actual != test.expected {
			t.Fatal("release scope mismatch")
		}
	}
}

func TestMCPGatewayDiscoveryForwardsFreshCredentialRevisions(t *testing.T) {
	var binding api.BindingRequest
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&binding); err != nil {
			t.Error(err)
		}
		if err := json.NewEncoder(w).Encode(api.Discovery{ConnectionID: "conn", AuthStatus: "authorized", Tools: []api.Tool{{Name: "read", InputSchema: json.RawMessage(`{"type":"object"}`), Execution: &api.ToolExecution{Type: "openapi", Method: "GET", Path: "/read"}}}}); err != nil {
			t.Error(err)
		}
	}))
	defer gateway.Close()
	client, _ := mcpgateway.New(gateway.URL, "service-token")
	handler, owner, body := gatewayMarketFixture(t, client)
	body = strings.Replace(body, `,"returnTo":"/w/workspace-a/connectors"`, "", 1)
	result := serveCapability(handler, "POST", mcpDiscoveryPath, body, owner, "discovery")
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"name":"read"`) {
		t.Fatalf("status=%d body=%s", result.Code, result.Body)
	}
	if !strings.Contains(result.Body.String(), `"execution":{"type":"openapi","method":"GET","path":"/read"}`) {
		t.Fatal("published discovery lost execution mapping", result.Body)
	}
	if binding.OwnerUserID != "alice" || binding.Version != "1.0.0" || binding.CredentialRevisions["artifact.MCP_TOKEN"] != 8 || binding.Purpose != "" {
		t.Fatalf("binding metadata=%v", binding)
	}
}
