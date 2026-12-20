package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestRemoteQueryAuthenticationInjectsEveryRequest 用真实 Streamable HTTP 验证初始化、
// 工具发现和工具调用都携带查询凭据，同时保留上游 URL 原有查询参数。
func TestRemoteQueryAuthenticationInjectsEveryRequest(t *testing.T) {
	var requests, missing atomic.Int32
	upstream := mcp.NewServer(&mcp.Implementation{Name: "query-auth", Version: "1"}, nil)
	upstream.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		values := r.URL.Query()
		if values.Get("api_key") != "personal-secret" || values.Get("tenant") != "blue" || values.Get("api_key") == "url-value" {
			missing.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	service := remoteService(t, map[string]string{"upstream.test": server.URL})
	request := remoteBinding("streamable-http", "/mcp?tenant=blue&api_key=url-value")
	request.Source.Headers = nil
	request.Source.Auth = api.Authentication{Type: "query"}
	request.Source.Query = map[string]string{"api_key": "personal-secret"}

	discovery, err := service.Discover(t.Context(), request)
	if err != nil || len(discovery.Tools) != 1 {
		t.Fatalf("discovery=%v err=%v", discovery, err)
	}
	result, err := service.callBinding(t.Context(), api.CallRequest{Binding: request, Name: "read", Arguments: json.RawMessage(`{}`)})
	if err != nil || result == nil || result.IsError {
		t.Fatalf("call=%v err=%v", result, err)
	}
	if requests.Load() < 3 || missing.Load() != 0 {
		t.Fatalf("requests=%d missing-query=%d", requests.Load(), missing.Load())
	}

	first, err := service.Prepare(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	request.Source.Query["api_key"] = "rotated-secret"
	second, err := service.Prepare(t.Context(), request)
	if err != nil || first.ConnectionID != second.ConnectionID {
		t.Fatalf("query rotation changed binding: %v %v", first, err)
	}
	stored, _, err := service.load(t.Context(), second.ConnectionID)
	if err != nil || stored.Binding.Source.Query["api_key"] != "rotated-secret" {
		t.Fatalf("stored query=%v err=%v", stored.Binding.Source.Query, err)
	}
}
