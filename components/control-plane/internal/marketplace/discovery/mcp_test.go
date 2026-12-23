package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDiscoveryReadsSchemaWithoutCallingTools(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "catalog-fixture", Version: "1"}, nil)
	called := false
	server.AddTool(&mcp.Tool{Name: "search", Description: "Search documents", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		called = true
		return &mcp.CallToolResult{}, nil
	})
	endpoint := httptest.NewTLSServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	defer endpoint.Close()
	tools, err := listTools(t.Context(), endpoint.URL, endpoint.Client())
	if err != nil || len(tools) != 1 || tools[0].Name != "search" || tools[0].InputSchema == nil || called {
		t.Fatalf("discovery tools=%v err=%v called=%v", tools, err, called)
	}
}

func plainMCPServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "plain-fixture", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "ping", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	endpoint := httptest.NewUnstartedServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	listener, err := net.Listen("tcp", net.JoinHostPort(privateLocalAddress(t), "0"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint.Listener = listener
	endpoint.Start()
	t.Cleanup(endpoint.Close)
	return endpoint
}

// privateLocalAddress 返回本机的一个内网 IPv4 地址。开关打开时内网地址可以连接，回环地址不能，
// 所以测试服务不能监听 127.0.0.1。没有内网地址的环境跳过测试。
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

func definitionFor(url string) json.RawMessage {
	return json.RawMessage(`{"mcpServers":{"fixture":{"url":"` + url + `"}}}`)
}

func TestMCPToolsReachesPlainPrivateAddressWhenPlaintextAllowed(t *testing.T) {
	endpoint := plainMCPServer(t)
	tools, err := MCPTools(t.Context(), mcpendpoint.Policy{AllowPlaintext: true}, definitionFor(endpoint.URL))
	if err != nil || len(tools) != 1 || tools[0].Name != "ping" {
		t.Fatalf("tools=%v err=%v", tools, err)
	}
}

func TestMCPToolsRejectsHTTPAndPrivateAddressesWhenPlaintextOff(t *testing.T) {
	endpoint := plainMCPServer(t)
	if _, err := MCPTools(t.Context(), mcpendpoint.Policy{}, definitionFor(endpoint.URL)); !errors.Is(err, ErrDiscovery) {
		t.Fatalf("http endpoint err=%v", err)
	}
	if _, err := MCPTools(t.Context(), mcpendpoint.Policy{}, definitionFor("https://127.0.0.1:1/mcp")); !errors.Is(err, ErrDiscovery) {
		t.Fatalf("private https endpoint err=%v", err)
	}
	if _, err := MCPTools(t.Context(), mcpendpoint.Policy{}, json.RawMessage(`{}`)); !errors.Is(err, ErrDiscovery) {
		t.Fatalf("empty definition err=%v", err)
	}
}

func TestPinnedDialFollowsPolicy(t *testing.T) {
	endpoint := plainMCPServer(t)
	address := strings.TrimPrefix(endpoint.URL, "http://")
	conn, err := pinnedDial(mcpendpoint.Policy{AllowPlaintext: true})(t.Context(), "tcp", address)
	if err != nil {
		t.Fatalf("allowed dial: %v", err)
	}
	_ = conn.Close()
	// 开关打开时，回环和云元数据地址仍然不能连接。
	for _, bad := range []string{"127.0.0.1:1", "[::1]:1", "169.254.169.254:80"} {
		if _, err := pinnedDial(mcpendpoint.Policy{AllowPlaintext: true})(t.Context(), "tcp", bad); !errors.Is(err, ErrDiscovery) {
			t.Errorf("open dial %s err=%v", bad, err)
		}
	}
	for _, bad := range []string{"127.0.0.1:1", "[::1]:1", "10.0.0.1:1", "169.254.169.254:80", "[::ffff:127.0.0.1]:1", "no-port"} {
		if _, err := pinnedDial(mcpendpoint.Policy{})(t.Context(), "tcp", bad); !errors.Is(err, ErrDiscovery) {
			t.Errorf("strict dial %s err=%v", bad, err)
		}
	}
}
