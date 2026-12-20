package capabilityhttp

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type renderedMCPConfiguration struct{ content string }

func (r renderedMCPConfiguration) ResolveForUse(context.Context, iam.Principal, environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	return environmentconfig.UseSnapshot{RenderedContent: []byte(r.content)}, nil
}

func TestMCPDiscoveryFollowsEndpointPolicy(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "plain", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "ping", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	// 回环地址在任何规则下都不能连接，所以测试服务监听本机的内网地址。
	endpoint := httptest.NewUnstartedServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	listener, err := net.Listen("tcp", net.JoinHostPort(privateLocalAddress(t), "0"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint.Listener = listener
	endpoint.Start()
	defer endpoint.Close()
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace-a"}}
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	content := `{"mcpServers":{"plain":{"url":"` + endpoint.URL + `"}}}`
	created, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "plain", DisplayName: "Plain", Content: []byte(content)})
	if err != nil {
		t.Fatal(err)
	}
	published, err := marketplace.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"assetId":"` + published.ID + `","workspaceId":"workspace-a","version":"1.0.0","environmentId":"dev"}`
	handler := New(Config{Marketplace: marketplace, MCPConfiguration: renderedMCPConfiguration{content}})
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, owner, "request-1"), http.StatusBadGateway, "marketplace.mcp.endpoint_rejected")
	handler.WithMCPPolicy(mcpendpoint.Policy{AllowPlaintext: true})
	if recorder := serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, owner, "request-2"); recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestMarketplaceCreateExplainsRejectedMCPEndpoint(t *testing.T) {
	owner := marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceAdmin)
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	marketplace.UseMCPPolicy(mcpendpoint.Policy{})
	handler := New(Config{Marketplace: marketplace})
	body := `{"kind":"mcp","name":"plain","displayName":"Plain","scope":"workspace","workspaceId":"workspace-a","content":{"mcpServers":{"plain":{"url":"http://mcp.internal.svc/mcp"}}}}`
	result := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", body, owner, "create-1"), http.StatusBadRequest, "marketplace.mcp.endpoint_rejected")
	if !strings.Contains(result.Info, "FUSION_MCP_ALLOW_PLAINTEXT") {
		t.Fatalf("info=%q", result.Info)
	}
	open, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	handler = New(Config{Marketplace: open})
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", body, owner, "create-2"), http.StatusCreated, "ok")
}

// privateLocalAddress 返回本机的一个内网 IPv4 地址；没有时跳过测试。
func privateLocalAddress(t *testing.T) string {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		if prefix, ok := address.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(prefix.IP); ok && ip.Unmap().Is4() && ip.Unmap().IsPrivate() {
				return ip.Unmap().String()
			}
		}
	}
	t.Skip("no private IPv4 address on this host")
	return ""
}
