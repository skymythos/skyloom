package application

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	assets "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestFusionOpenAPIThroughGateway 使用真实控制面装配、PostgreSQL 和独立 Gateway。
// 只投影正式合同中的三个 GET；不使用模型、Sandbox 或模拟业务响应。
func TestFusionOpenAPIThroughGateway(t *testing.T) {
	if os.Getenv("FUSION_SELF_OPENAPI_TEST") != "1" {
		t.Skip("set FUSION_SELF_OPENAPI_TEST=1, FUSION_SELF_OPENAPI_LISTEN and configure a real Gateway and test PostgreSQL")
	}
	gatewayURL, token, listen := os.Getenv("FUSION_MCP_GATEWAY_URL"), os.Getenv("FUSION_MCP_GATEWAY_TOKEN"), os.Getenv("FUSION_SELF_OPENAPI_LISTEN")
	if gatewayURL == "" || token == "" || listen == "" || os.Getenv("FUSION_TEST_DATABASE_URL") == "" {
		t.Fatal("Gateway URL/token, test PostgreSQL and a non-loopback control-plane listen address are required")
	}
	setSmokeEnvironment(t)
	t.Setenv("FUSION_MCP_GATEWAY_URL", gatewayURL)
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", token)
	t.Setenv("FUSION_MCP_ALLOW_PLAINTEXT", "true")
	stack, server := selfOpenAPIServer(t, listen)
	binding := selfOpenAPIBinding(t, stack, server.URL)
	client, err := mcpgateway.New(gatewayURL, token)
	if err != nil {
		t.Fatal(err)
	}
	verifySelfOpenAPI(t, client, binding, server.URL)
}

func selfOpenAPIServer(t *testing.T, listen string) (*smokeStack, *httptest.Server) {
	t.Helper()
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	_ = server.Listener.Close()
	server.Listener = listener
	t.Cleanup(server.Close)
	stack := selfOpenAPIStack(t)
	layer, err := assembleHTTP(stack.life, stack.mux, stack.rt, stack.c)
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = layer.servers.console.Handler
	server.Start()
	return stack, server
}

func selfOpenAPIStack(t *testing.T) *smokeStack {
	t.Helper()
	stack := &smokeStack{life: newLifecycle(), mux: http.NewServeMux()}
	t.Cleanup(stack.life.Close)
	opts := smokeOptions(t)
	opts.MCPPolicy = mcpendpoint.Policy{AllowPlaintext: true}
	calls := 0
	var err error
	providers := sandboxProviderModes{task: "e2b", development: "agent-sandbox"}
	stack.rt, err = assembleRuntime(stack.life, opts, providers, false, fakeAgentSandboxFactory(t, &calls, nil))
	if err != nil {
		t.Fatal(err)
	}
	stack.c, err = assembleCollaboration(stack.life, stack.rt.foundation, stack.rt.services, stack.rt.execution)
	if err != nil {
		t.Fatal(err)
	}
	stack.w, err = assembleWorkforce(stack.mux, stack.rt, stack.c)
	if err != nil {
		t.Fatal(err)
	}
	return stack
}

func selfOpenAPIBinding(t *testing.T, stack *smokeStack, baseURL string) api.BindingRequest {
	t.Helper()
	identities := stack.rt.foundation.identity.service
	user, err := identities.Bootstrap(t.Context(), iam.BootstrapInput{Email: "self-openapi@fusion-local.test", DisplayName: "Self OpenAPI", Password: "self-openapi-local-password", OrganizationName: "Self OpenAPI", OrganizationSlug: "self-openapi"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := identities.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil || len(principal.WorkspaceIDs) == 0 {
		t.Fatal("bootstrap workspace missing", err)
	}
	_, cookies := selfOpenAPIHTTP(t, baseURL, "/auth/login", http.MethodPost, `{"email":"self-openapi@fusion-local.test","password":"self-openapi-local-password"}`, "", http.StatusNoContent)
	var cookie string
	for _, value := range cookies {
		if value.Name == "fusion_session" {
			cookie = (&http.Cookie{Name: value.Name, Value: value.Value}).String()
		}
	}
	if cookie == "" {
		t.Fatal("real login did not issue a browser session")
	}
	source := api.Source{Type: "openapi", URL: baseURL, Document: selfOpenAPIDocument(t), Auth: api.Authentication{Type: "header"}, Headers: map[string]string{"Cookie": "{{artifact.SESSION_COOKIE}}"}}
	content, err := json.Marshal(mcpgateway.Definition{Servers: map[string]api.Source{"fusion": source}})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := assets.MCPArtifactKeys(content)
	if err != nil || !slices.Equal(keys, []string{"SESSION_COOKIE"}) {
		t.Fatalf("invalid OpenAPI asset definition: bytes=%d templates=%t keys=%v error=%v", len(content), strings.Contains(source.Document, "{{"), keys, err)
	}
	catalog := stack.rt.foundation.stores.marketplaceAssetService
	asset, err := catalog.Create(t.Context(), principal, assets.CreateRequest{Kind: assets.KindMCP, Name: "fusion-self-openapi", DisplayName: "Fusion Self OpenAPI", Scope: assets.ScopeWorkspace, WorkspaceID: principal.WorkspaceIDs[0], Content: content})
	if err != nil {
		t.Fatal("create Workspace OpenAPI MCP asset:", err)
	}
	asset, err = catalog.Publish(t.Context(), principal, assets.PublishRequest{AssetID: asset.ID, Scope: assets.ScopeWorkspace, Version: "1.0.0", Notes: "self OpenAPI acceptance", ExpectedRevision: asset.Revision})
	if err != nil {
		t.Fatal("publish Workspace OpenAPI MCP asset:", err)
	}
	source.Headers = map[string]string{"Cookie": cookie}
	return api.BindingRequest{OwnerUserID: user.ID, WorkspaceID: principal.WorkspaceIDs[0], EnvironmentID: "default", AssetID: asset.ID, Version: "1.0.0", Source: source}
}

func verifySelfOpenAPI(t *testing.T, gateway *mcpgateway.Client, binding api.BindingRequest, baseURL string) {
	t.Helper()
	prepared, err := gateway.Prepare(t.Context(), binding)
	if err != nil {
		t.Fatal("prepare Fusion OpenAPI binding:", err)
	}
	session := selfOpenAPISession(t, prepared)
	tools, err := session.ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"adminWorkspaceList", "authMeGet", "systemHealthGet"}) {
		t.Fatalf("unexpected tools: %v", names)
	}
	projection, err := json.Marshal(struct {
		Prepared api.Prepared
		Tools    []*mcp.Tool
	}{prepared, tools.Tools})
	if err != nil || strings.Contains(string(projection), "fusion_session") || strings.Contains(string(projection), binding.Source.Headers["Cookie"]) {
		t.Fatal("upstream cookie escaped into runtime configuration or tool schema", err)
	}
	me := selfOpenAPICall(t, session, "authMeGet", map[string]any{}, http.StatusOK, "ok")
	var identity struct {
		UserID string `json:"userId"`
	}
	if json.Unmarshal(me.Data, &identity) != nil || identity.UserID != binding.OwnerUserID {
		t.Fatal("MCP response did not identify the logged-in Fusion user")
	}
	selfOpenAPICall(t, session, "systemHealthGet", map[string]any{}, http.StatusOK, "ok")
	workspaces := selfOpenAPICall(t, session, "adminWorkspaceList", map[string]any{"query": map[string]any{"page": 1, "size": 1}}, http.StatusOK, "ok")
	var items []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(workspaces.Data, &items) != nil || len(items) != 1 || items[0].ID == "" || workspaces.Total < 1 {
		t.Fatal("query mapping or workspace list envelope was lost")
	}
	selfOpenAPIHTTP(t, baseURL, "/auth/logout", http.MethodPost, "{}", binding.Source.Headers["Cookie"], http.StatusNoContent)
	selfOpenAPICall(t, session, "authMeGet", map[string]any{}, http.StatusUnauthorized, "")
	t.Log("real OpenAPI → Gateway → MCP tools/list and tools/call → Fusion HTTP mux/auth/PG passed; revoked session returned HTTP 401 and isError")
}
