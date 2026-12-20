package workspaceagent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type stubSelectedMCP struct {
	servers []native.MCPServer
	calls   int
}

func (s *stubSelectedMCP) ResolveSelectedMCP(context.Context, iam.Principal, string, string, *artifactruntime.Selection) ([]native.MCPServer, error) {
	s.calls++
	return s.servers, nil
}

func TestResolveEinoMCPToolsDiscoversAndExecutesGatewayTools(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "lark-mock", Version: "1"}, nil)
	srv.AddTool(&mcp.Tool{
		Name:        "lark_doc-read_with_a_very_long_identifier_exceeding_forty_eight_chars",
		Description: "Read Lark document",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"doc":{"type":"string"}},"required":["doc"]}`),
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "doc:" + string(req.Params.Arguments)}},
		}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if r.Header.Get("Authorization") != "Bearer lease-tok" {
			return nil
		}
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true})
	httpSrv := httptest.NewServer(handler)
	defer httpSrv.Close()

	resolver := &stubSelectedMCP{
		servers: []native.MCPServer{{
			CapabilityID:   "builtin-lark",
			CapabilityName: "lark",
			Name:           "selected-lark",
			URL:            strings.Replace(httpSrv.URL, "127.0.0.1", "localhost", 1),
			Headers:        []native.HTTPHeader{{Name: "Authorization", Value: "Bearer lease-tok"}},
		}},
	}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{
		Config: workspaceagent.WorkerConfigForTest(workspaceagent.TestWorkerConfig{
			Repository:  chattest.NewMemoryRepository(),
			Principals:  workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}},
			SelectedMCP: resolver,
			MCPPolicy:   mcpendpoint.Policy{AllowPlaintext: true},
		}),
	})
	turn := workspaceagent.Turn{
		ID:          "turn-1",
		WorkspaceID: "ws-1",
		MCPSelection: &artifactruntime.Selection{
			EnvironmentID: "default",
			Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: "builtin-lark", Version: "1.0.0", TemplateVersion: "1.0.0"}},
		},
	}
	tools, prompt, err := worker.ResolveEinoMCPToolsForTest(t.Context(), iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}, turn)
	if err != nil || len(tools) != 1 || !strings.Contains(prompt, "lark_connections_list") {
		t.Fatalf("unexpected tools/prompt: len=%d err=%v prompt=%q", len(tools), err, prompt)
	}
	if strings.Contains(prompt, "/internal/") {
		t.Fatalf("internal route leaked in prompt: %q", prompt)
	}
	if len(tools[0].Definition().Name) > 48 {
		t.Fatalf("tool name exceeds 48 chars: %s", tools[0].Definition().Name)
	}
	out, callErr := tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID:      "turn-1",
		WorkspaceID: "ws-1",
		Name:        tools[0].Definition().ProviderName(),
		Arguments:   json.RawMessage(`{"doc":"dox1"}`),
	})
	if callErr != nil || !strings.Contains(string(out), `dox1`) {
		t.Fatalf("tool invocation failed: out=%s err=%v", string(out), callErr)
	}
}
