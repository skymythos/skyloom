package managed

import (
	"encoding/json"
	"strings"
	"testing"

	taskruntime "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/runtime"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func TestManagedFinalContentUsesLatestCurrentFormalMessage(t *testing.T) {
	var composer chatcontent.Composer
	composer.AppendText("说明")
	composer.Present("call", json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`))
	composer.AppendText("结论")
	event := func(node string, attempt int, id string, revision uint64, parts []contentv1.Part) taskruntime.ManagedEvent {
		data, _ := json.Marshal(map[string]any{"message": contentv1.Snapshot{ID: id, Role: "assistant", Content: parts, ContentRevision: revision}})
		return taskruntime.ManagedEvent{WorkNodeID: node, Attempt: attempt, Data: data}
	}
	current := composer.Parts()
	events := []taskruntime.ManagedEvent{
		event(managedWorkNodeID, 2, "old-attempt", 1, chatcontent.FromResult("old", nil)),
		event("other", 1, "other-node", 1, chatcontent.FromResult("private", nil)),
		event(managedWorkNodeID, 1, "current", 3, current),
		event(managedWorkNodeID, 1, "current", 2, chatcontent.FromResult("stale", nil)),
	}
	message := managedFinalSnapshot(events)
	if message == nil {
		t.Fatal("message missing")
	}
	got := chatcontent.Clone(message.Content)
	if len(got) != 3 || got[0].Text != "说明" || got[1].ToolCallID != "call" || got[2].Text != "结论" {
		t.Fatalf("wrong result: %#v", got)
	}
	got[1].Candidate[0] = '!'
	if !json.Valid(current[1].Candidate) {
		t.Fatal("result aliases stored content")
	}
}

func TestManagedLegacyReceiptNormalizesOnce(t *testing.T) {
	artifact := managedrole.UIArtifact{ToolCallID: "call", Candidate: json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`)}
	stored := managedExecutionRecord{State: managedrole.StateCompleted, Text: "结论", UIArtifacts: []managedrole.UIArtifact{artifact}}
	got := stored.execution()
	if len(got.Content) != 2 || got.Content[0].Type != "ui" || got.Content[1].Text != "结论" {
		t.Fatalf("legacy result lost: %#v", got)
	}
	stored.State = managedrole.StateFailed
	if got = stored.execution(); len(got.Content) != 0 {
		t.Fatalf("failed receipt leaked UI: %#v", got.Content)
	}
	stored.State, stored.Content = managedrole.StateCompleted, []contentv1.Part{}
	got = stored.execution()
	encoded, err := json.Marshal(got)
	if err != nil || got.Content == nil || len(got.Content) != 0 || !strings.Contains(string(encoded), `"content":[]`) {
		t.Fatal("explicit empty content restored legacy output")
	}
}
