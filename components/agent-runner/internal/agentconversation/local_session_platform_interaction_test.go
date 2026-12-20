package agentconversation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 平台操作确认和本地提问同时启用时，首次启动与续聊都应把两个独立 MCP 交给真实 Manager。
func TestPlatformInteractionAndLocalQuestionReachManagerACP(t *testing.T) {
	t.Parallel()
	platform := mcp.NewServer(&mcp.Implementation{Name: "platform-interaction-fixture", Version: "1"}, nil)
	platform.AddTool(&mcp.Tool{Name: "platform_operation_invoke__v1", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "{}"}}}, nil
	})
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return platform }, &mcp.StreamableHTTPOptions{Stateless: true}))
	t.Cleanup(endpoint.Close)
	remote := native.MCPServer{Name: "skymythos-platform-interaction", URL: endpoint.URL}
	store, server, log, auth := startSessionNativeFixture(t)
	acceptSessionNativeTurn(t, store, server, auth, "one", remote)
	acceptSessionNativeTurn(t, store, server, auth, "two", remote)

	records := readNativeFixtureCaptures(t, log)
	if len(records) != 2 || records[0].Method != "session/new" || records[1].Method != "session/load" {
		t.Fatalf("session requests: %+v", records)
	}
	for _, record := range records {
		if record.PrivateLeaked || len(record.Servers) != 4 {
			t.Fatalf("private endpoint exposed or wrong servers: %+v", record)
		}
		names := map[string]bool{}
		for _, entry := range record.Servers {
			if names[entry.Name] {
				t.Fatalf("duplicate MCP server %q", entry.Name)
			}
			names[entry.Name] = true
			if entry.Name == remote.Name && !slices.Equal(entry.Tools, []string{"platform_operation_invoke__v1"}) {
				t.Fatalf("platform interaction tools: %+v", entry.Tools)
			}
			if entry.Name == "skymythos-user-question" && !slices.Equal(entry.Tools, []string{native.SessionToolAskUser}) {
				t.Fatalf("local question tools: %+v", entry.Tools)
			}
		}
		if !names[remote.Name] || !names["skymythos-user-question"] {
			t.Fatalf("missing interaction endpoint: %+v", names)
		}
	}
}
