package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLarkEnterpriseDiscoverCallAndResourceProxy(t *testing.T) {
	mgmtToken := strings.Repeat("g", 32)
	signingKey := []byte(strings.Repeat("k", 32))

	var lastCtxHeader string
	var lastReq api.BuiltinLarkRequest
	policyEnabled := true

	cpMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+mgmtToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == api.BuiltinPolicyPath {
			_ = json.NewEncoder(w).Encode(api.BuiltinPolicy{Builtin: true, Enabled: policyEnabled})
			return
		}
		if r.URL.Path != api.BuiltinLarkPath {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		var req api.BuiltinLarkRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		lastReq = req
		shared := strings.HasPrefix(req.Purpose, api.LarkSharedGroupPurposePrefix)
		grant := api.BuiltinLarkGrant{
			Enabled:            policyEnabled,
			ManagedCallAllowed: true,
			Provider:           "feishu",
			AppID:              "cli_app_gw",
			AppUserScopes:      []string{"im:message"},
			Shared:             shared,
			WorkspaceID:        req.WorkspaceID,
			OwnerUserID:        req.OwnerUserID,
			Connections: []api.BuiltinLarkConnectionSummary{
				{ID: "conn-1", Provider: "feishu", AppID: "cli_app_gw", ExternalSubject: "ou_1", ExternalTenantID: "t_1", Ready: true, Active: true},
			},
		}
		if req.Mode == api.LarkModeCall {
			grant.SelectedConnectionID = "conn-1"
			grant.UserAccessToken = "live-uat-secret"
			grant.FileBridgeURL = "http://control-plane.internal/internal/v1/lark-file-bridge"
			grant.FileBridgeToken = "bridge-tok"
		}
		_ = json.NewEncoder(w).Encode(grant)
	}))
	defer cpMock.Close()

	mockLarkMCP := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if r.Header.Get("Authorization") != "Bearer "+mgmtToken {
			return mcp.NewServer(&mcp.Implementation{Name: "unauth", Version: "1"}, nil)
		}
		lastCtxHeader = r.Header.Get(api.LarkContextHeader)
		decoded, err := api.DecodeLarkContextHeader(lastCtxHeader)
		if err != nil {
			return mcp.NewServer(&mcp.Implementation{Name: "bad", Version: "1"}, nil)
		}
		srv := mcp.NewServer(&mcp.Implementation{Name: "fusion-lark-mcp", Version: "1"}, &mcp.ServerOptions{
			Capabilities: &mcp.ServerCapabilities{
				Tools:     &mcp.ToolCapabilities{},
				Resources: &mcp.ResourceCapabilities{},
			},
		})
		srv.AddTool(&mcp.Tool{
			Name:        "lark_im_chat_messages_list",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"chat_id":{"type":"string"}}}`),
		}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: decoded.UserAccessToken + "|" + decoded.FileBridgeToken}},
			}, nil
		})
		srv.AddResource(&mcp.Resource{
			URI:      "skill://lark-shared/SKILL.md",
			Name:     "lark-shared/SKILL.md",
			MIMEType: "text/markdown",
		}, func(_ context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{URI: "skill://lark-shared/SKILL.md", MIMEType: "text/markdown", Text: "# MCP Adapted"}},
			}, nil
		})
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true}))
	defer mockLarkMCP.Close()

	gwMock := httptest.NewServer(nil)
	gwService, err := New(Config{
		Store:           storage.NewMemory(),
		ManagementToken: mgmtToken,
		BuiltinURL:      cpMock.URL + api.BuiltinPolicyPath,
		LarkMCPURL:      mockLarkMCP.URL,
		SigningKey:      signingKey,
		BaseURL:         gwMock.URL,
		Policy:          mcpendpoint.Policy{},
	})
	if err != nil {
		t.Fatalf("New gateway: %v", err)
	}
	gwMock.Config.Handler = gwService.Handler()
	defer gwMock.Close()

	binding := api.BindingRequest{
		OwnerUserID:   "user-1",
		WorkspaceID:   "ws-1",
		EnvironmentID: "env-1",
		AssetID:       "00000000-0000-0000-0000-000000000001",
		Version:       "1.0.0",
		Purpose:       api.FormatLarkSharedGroupPurpose("feishu", "t_1", "oc_shared"),
		Source: api.Source{
			Type:      "remote_mcp",
			URL:       "https://open.larksuite.com/mcp",
			Transport: "streamable-http",
			Auth:      api.Authentication{Type: api.AuthTypeEnterpriseConnector},
		},
	}

	disc, err := gwService.Discover(t.Context(), binding)
	if err != nil {
		t.Fatalf("Discover error = %v", err)
	}
	if disc.AuthStatus != "authorized" || len(disc.Tools) != 1 || disc.Tools[0].Name != "lark_im_chat_messages_list" {
		t.Fatalf("unexpected discovery: %+v", disc)
	}

	binding.ManagedScope = &api.ManagedToolScope{
		WorkspaceID:   "ws-1",
		SessionID:     "sess-1",
		ServerName:    "lark",
		DefaultPolicy: "allow",
	}
	prepared, err := gwService.Prepare(t.Context(), binding)
	if err != nil {
		t.Fatalf("Prepare error = %v", err)
	}
	clientTransport := &mcp.StreamableClientTransport{
		Endpoint:   prepared.URL,
		HTTPClient: &http.Client{Transport: larkTestBearerRT{base: http.DefaultTransport, auth: prepared.Headers["Authorization"]}},
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "1"}, nil).Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatalf("connect gateway mcp: %v", err)
	}
	defer func() { _ = session.Close() }()

	callRes, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "lark_im_chat_messages_list",
		Arguments: map[string]any{"chat_id": "oc_shared", "connection_id": "conn-1"},
	})
	if err != nil || callRes.IsError {
		t.Fatalf("CallTool failed: %v / %+v", err, callRes)
	}
	if lastReq.ConnectionID != "conn-1" || lastReq.ManagedCall == nil {
		t.Fatalf("control plane did not receive connection_id or managedCall: %+v", lastReq)
	}
	if txt := callRes.Content[0].(*mcp.TextContent).Text; txt != "live-uat-secret|bridge-tok" {
		t.Fatalf("unexpected tool result: %q", txt)
	}

	resList, err := session.ListResources(t.Context(), nil)
	if err != nil || len(resList.Resources) != 1 {
		t.Fatalf("ListResources via proxy failed: %v / %+v", err, resList)
	}
	resRead, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "skill://lark-shared/SKILL.md"})
	if err != nil || len(resRead.Contents) != 1 || resRead.Contents[0].Text != "# MCP Adapted" {
		t.Fatalf("ReadResource via proxy failed: %v / %+v", err, resRead)
	}

	policyEnabled = false
	if _, err := gwService.Discover(t.Context(), binding); err == nil {
		t.Fatal("expected forbidden after enterprise policy disable")
	}
}

type larkTestBearerRT struct {
	base http.RoundTripper
	auth string
}

func (rt larkTestBearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	c.Header.Set("Authorization", rt.auth)
	return rt.base.RoundTrip(c)
}
