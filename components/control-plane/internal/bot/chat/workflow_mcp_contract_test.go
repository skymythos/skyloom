package workspaceagent_test

import (
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWorkflowToolsExposeMCPObjectSchemas(t *testing.T) {
	tools, _, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	server, err := platformmcp.NewServer(turn.ID, turn.WorkspaceID, resolved)
	if err != nil {
		t.Fatal(err)
	}
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "contract-test", Version: "1"}, nil).Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	listed, err := clientSession.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	wanted := map[string]bool{workspaceagent.PrepareWorkflowToolName: false, workspaceagent.StartWorkflowToolName: false}
	for _, tool := range listed.Tools {
		for label, schema := range map[string]any{"input": tool.InputSchema, "output": tool.OutputSchema} {
			encoded, err := json.Marshal(schema)
			var decoded map[string]any
			if err != nil || json.Unmarshal(encoded, &decoded) != nil || decoded["type"] != "object" {
				t.Fatalf("tool %s %s schema must have root type object: %s (marshal error: %v)", tool.Name, label, encoded, err)
			}
			if label != "output" || (tool.Name != workspaceagent.PrepareWorkflowToolName && tool.Name != workspaceagent.StartWorkflowToolName) {
				continue
			}
			branches, ok := decoded["oneOf"].([]any)
			if !ok || len(branches) != 2 {
				t.Fatalf("tool %s output schema lost oneOf branches: %s", tool.Name, encoded)
			}
		}
		if _, ok := wanted[tool.Name]; ok {
			wanted[tool.Name] = true
		}
	}
	for name, found := range wanted {
		if !found {
			t.Errorf("tool %s missing from MCP ListTools", name)
		}
	}
}
