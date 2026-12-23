package managedruntime

import (
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func TestManagedOutputAllowsUIOnlyAndRejectsFailedOutput(t *testing.T) {
	candidate := json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`)
	content := chatcontent.FromResult("", []contentv1.Artifact{{ToolCallID: "call", Candidate: candidate}})
	value := Execution{ID: "execution", State: StateCompleted, Content: content}
	output, err := mapExecution(value)
	if err != nil || output.Status != collaboration.SessionReady || output.Text != "" || len(output.Content) != 1 || output.Content[0].ToolCallID != "call" {
		t.Fatalf("UI-only result lost: %#v, %v", output, err)
	}
	value.State = StateFailed
	if output, err = mapExecution(value); err == nil || len(output.Content) != 0 {
		t.Fatalf("failure leaked output: %#v, %v", output, err)
	}
}
