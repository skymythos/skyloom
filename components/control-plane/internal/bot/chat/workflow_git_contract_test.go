package workspaceagent_test

import (
	"encoding/json"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"strings"
	"testing"
)

func TestWorkflowResolvesGitWithoutExposingConnectorID(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	resolved, prompt, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal([]byte(workspaceagent.PrepareWorkflowInputSchema), &schema); err != nil {
		t.Fatal(err)
	}
	if _, exposed := schema.Properties["gitConnectorId"]; exposed || !strings.Contains(prompt, "不得询问用户 Git Connector ID") {
		t.Fatal("Workflow exposes internal Git configuration")
	}
	output := callWorkflowTool(t, resolved, workspaceagent.PrepareWorkflowToolName, turn, workflowPrepareArguments())
	if output["status"] != "applied" || len(executor.requests) != 1 || executor.requests[0].GitConnectorID != "" {
		t.Fatalf("Workflow did not delegate Git resolution: %#v, %#v", output, executor.requests)
	}
}
