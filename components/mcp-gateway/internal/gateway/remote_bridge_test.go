package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 两端都走真实 SDK 与 HTTP 路由，验证 Gateway 能桥接四种组合且不会重放调用。
// remoteFixture 在每个上游请求检查个人凭据；下游始终只持有绑定 lease。
func TestRemoteHTTPTransportBridgeMatrix(t *testing.T) {
	for _, upstream := range []string{"streamable-http", "sse"} {
		for _, downstream := range []string{"streamable-http", "sse"} {
			t.Run(downstream+"_to_"+upstream, func(t *testing.T) {
				s, stats := remoteFixture(t, 0)
				server := httptest.NewServer(s.Handler())
				t.Cleanup(server.Close)
				s.config.BaseURL = server.URL
				path := "/streamable"
				if upstream == "sse" {
					path = "/sse"
				}
				prepared, err := s.Prepare(t.Context(), remoteBinding(upstream, path))
				if err != nil {
					t.Fatal(err)
				}
				var session *mcp.ClientSession
				if downstream == "sse" {
					session, _ = connectSSE(t, prepared)
				} else {
					session = connectBridgeStreamable(t, prepared)
				}
				tools, err := session.ListTools(t.Context(), nil)
				if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "read" || stats.calls.Load() != 0 {
					t.Fatalf("tools=%v err=%v calls=%d", tools, err, stats.calls.Load())
				}
				result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
				if err != nil || result.IsError || stats.calls.Load() != 1 {
					t.Fatalf("result=%v err=%v calls=%d", result, err, stats.calls.Load())
				}
				if (upstream == "sse") != (stats.gets.Load() > 0) {
					t.Fatalf("wrong upstream transport: %s GET=%d", upstream, stats.gets.Load())
				}
			})
		}
	}
}

func connectBridgeStreamable(t *testing.T, prepared api.Prepared) *mcp.ClientSession {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second, Transport: headerTransport{base: http.DefaultTransport, headers: prepared.Headers}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	transport := &mcp.StreamableClientTransport{Endpoint: prepared.URL, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "bridge-acceptance", Version: "1"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal("Streamable bridge connection failed", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}
