package agentsession

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNativeDeepSeekCoordinatorRoleChangePreservesHistoryAndWriteBoundary(t *testing.T) {
	target := filepath.Join(t.TempDir(), "coordinator-write.txt")
	var calls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1)%2 == 1 {
			writeDeepSeekToolSSE(w, "write", map[string]string{"file_path": target, "content": "approved", "sandbox_permissions": "danger-full-access", "justification": "Write the file authorized by this test."})
			return
		}
		writeDeepSeekSSE(w, "OK")
	}))
	defer gateway.Close()
	manager, input := deepSeekManager(t, gateway.URL)
	defer func() { _ = manager.Close() }()
	input.ProjectCoordinator = true
	first := runDeepSeekTurn(t, manager, input)
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("coordinator executed a local write")
	}
	input.TurnID, input.ProjectCoordinator = "turn-2", false
	if second := runDeepSeekTurn(t, manager, input); first == "" || first != second {
		t.Fatalf("role change replaced native history: %q -> %q", first, second)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "approved" {
		t.Fatalf("ordinary execution did not regain approved tools: %q %v", data, err)
	}
}

func TestNativeDeepSeekCoordinatorKeepsFrozenMCPDispatch(t *testing.T) {
	var modelCalls, dispatchCalls atomic.Int32
	tools := mcp.NewServer(&mcp.Implementation{Name: "coordinator-test", Version: "1"}, nil)
	tools.AddTool(&mcp.Tool{Name: "project_thread_dispatch__v1", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		dispatchCalls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "accepted"}}}, nil
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return tools }, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true}))
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if modelCalls.Add(1) == 1 {
			var body struct {
				Tools []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tools"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			for _, tool := range body.Tools {
				if strings.Contains(tool.Function.Name, "project_thread_dispatch") {
					writeDeepSeekToolSSE(w, tool.Function.Name, map[string]string{})
					return
				}
			}
			t.Error("coordinator lost frozen MCP dispatch")
		}
		writeDeepSeekSSE(w, "OK")
	})
	gateway := httptest.NewServer(mux)
	defer gateway.Close()
	manager, input := deepSeekManager(t, gateway.URL)
	defer func() { _ = manager.Close() }()
	input.ProjectCoordinator = true
	input.MCPServers = []native.MCPServer{{Name: "skymythos-platform", URL: gateway.URL + "/mcp"}}
	runDeepSeekTurn(t, manager, input)
	if dispatchCalls.Load() != 1 {
		t.Fatalf("frozen MCP dispatched %d times", dispatchCalls.Load())
	}
}
