package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPCallUsesRequestCredentialAndUserIdentity(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "lark-contract", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "docx_builtin_import", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"useUAT": map[string]any{"type": "boolean"}}}}, func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			User bool `json:"useUAT"`
		}
		if json.Unmarshal(r.Params.Arguments, &args) != nil || !args.User {
			t.Error("lost user identity")
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"result":{"token":"doc"}}`}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	endpoint := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer personal-fixture" {
			t.Error("lost personal header")
		}
		handler.ServeHTTP(w, r)
	}))
	listener, err := net.Listen("tcp", net.JoinHostPort(privateLocalAddress(t), "0"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint.Listener = listener
	endpoint.Start()
	defer endpoint.Close()
	definition, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"lark": map[string]any{"url": endpoint.URL, "headers": map[string]any{"Authorization": "Bearer personal-fixture"}}}})
	raw, err := MCPCall(t.Context(), mcpendpoint.Policy{AllowPlaintext: true}, definition, "docx_builtin_import", map[string]any{"useUAT": true})
	if err != nil || string(raw) != `{"result":{"token":"doc"}}` {
		t.Fatalf("result=%s err=%v", raw, err)
	}
	if _, err = MCPCall(t.Context(), mcpendpoint.Policy{}, definition, "docx_builtin_import", nil); !errors.Is(err, ErrDiscovery) {
		t.Fatalf("endpoint policy bypassed: %v", err)
	}
}

func TestToolJSONRejectsAmbiguousAndInvalidContent(t *testing.T) {
	for _, content := range [][]mcp.Content{nil, {&mcp.TextContent{Text: "not JSON"}}, {&mcp.TextContent{Text: `{}`}, &mcp.TextContent{Text: `{}`}}, {&mcp.ImageContent{}}} {
		if _, err := toolJSON(&mcp.CallToolResult{Content: content}); !errors.Is(err, ErrToolCall) {
			t.Fatalf("accepted ambiguous result: %v", err)
		}
	}
}
