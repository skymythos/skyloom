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

func TestRemoteCallLearnsParameterHeadersBeforeSingleInvocation(t *testing.T) {
	var calls atomic.Int32
	upstream := mcp.NewServer(&mcp.Implementation{Name: "parameter-headers", Version: "1"}, nil)
	upstream.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"repo": map[string]any{"type": "string", "x-mcp-header": "Repo"}}, "required": []string{"repo"}}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "actual public README"}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	server := httptest.NewServer(handler)
	defer server.Close()
	service := remoteService(t, map[string]string{"upstream.test": server.URL})
	result, err := service.callBinding(t.Context(), api.CallRequest{Binding: remoteBinding("streamable-http", "/mcp"), Name: "read", Arguments: json.RawMessage(`{"repo":"octocat/Hello-World"}`)})
	if err != nil || result == nil || result.IsError || calls.Load() != 1 {
		t.Fatalf("fresh-session parameter headers: result=%+v err=%v calls=%d", result, err, calls.Load())
	}
	if result.Content[0].(*mcp.TextContent).Text != "actual public README" {
		t.Fatal("upstream result changed")
	}
}
