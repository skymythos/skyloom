package acpdriver

import (
	"encoding/json"
	"strings"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	acp "github.com/coder/acp-go-sdk"
)

func TestTaskMessageContentTracksOrderedUpdatesAndAttempts(t *testing.T) {
	var events []dagrun.Event
	driver := &Driver{config: Config{Emit: func(event dagrun.Event) { events = append(events, event) }}}
	request := dagrun.StageRequest{TaskID: "task", Stage: dagrun.Stage{ID: "stage"}, Attempt: 1}
	adapter := Adapter{RuntimeID: "codex", Version: "test"}
	send := func(update acp.SessionUpdate) {
		driver.handleUpdate(request, adapter, acp.SessionNotification{SessionId: "session", Update: update})
	}
	text := func(value string) acp.SessionUpdate {
		return acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{Content: acp.TextBlock(value)}}
	}
	completed := acp.ToolCallStatusCompleted
	raw := `{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`
	tool := acp.SessionUpdate{ToolCallUpdate: &acp.SessionToolCallUpdate{ToolCallId: "call", Status: &completed, RawOutput: raw}}
	send(text("说明"))
	send(tool)
	send(tool)
	send(text("结论"))
	var snapshots []contentv1.Snapshot
	for _, event := range events {
		if event.Type != "session.assistant_message" {
			continue
		}
		var data struct {
			Message contentv1.Snapshot `json:"message"`
		}
		if err := json.Unmarshal(event.Data, &data); err != nil {
			t.Fatal(err)
		}
		snapshots = append(snapshots, data.Message)
	}
	if len(snapshots) != 3 {
		t.Fatalf("unexpected message snapshots: %#v", snapshots)
	}
	last := snapshots[2]
	if last.ID == "" || snapshots[0].ID != last.ID || snapshots[1].ID != last.ID || last.ContentRevision != 3 || len(last.Content) != 3 || last.Content[0].Text != "说明" || last.Content[1].ToolCallID != "call" || last.Content[2].Text != "结论" {
		t.Fatalf("wrong ordered content: %#v", snapshots)
	}
	request.Attempt = 2
	send(tool)
	var uiOnly struct {
		Message contentv1.Snapshot `json:"message"`
	}
	if err := json.Unmarshal(events[len(events)-1].Data, &uiOnly); err != nil {
		t.Fatal(err)
	}
	if uiOnly.Message.ID == last.ID || len(uiOnly.Message.Content) != 1 || uiOnly.Message.Content[0].Type != "ui" {
		t.Fatalf("attempt/UI-only isolation failed: %#v", uiOnly)
	}
}

func TestTaskMessageClearsOnlyExplicitReplacementAndKeepsLargeSnapshot(t *testing.T) {
	var events []dagrun.Event
	driver := &Driver{config: Config{Emit: func(event dagrun.Event) { events = append(events, event) }}}
	request := dagrun.StageRequest{TaskID: "task", Stage: dagrun.Stage{ID: "stage"}, Attempt: 1}
	status := acp.ToolCallStatusCompleted
	send := func(output any) {
		driver.handleUpdate(request, Adapter{RuntimeID: "codex", Version: "test"}, acp.SessionNotification{SessionId: "s", Update: acp.SessionUpdate{ToolCallUpdate: &acp.SessionToolCallUpdate{ToolCallId: "call", Status: &status, RawOutput: output}}})
	}
	send(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`)
	initial := len(events)
	send(nil)
	if len(events) != initial+1 {
		t.Fatal("sparse status update replaced UI")
	}
	send("non-UI result")
	var data struct {
		Message contentv1.Snapshot `json:"message"`
	}
	if err := json.Unmarshal(events[len(events)-1].Data, &data); err != nil || data.Message.Content == nil || len(data.Message.Content) != 0 {
		t.Fatalf("explicit replacement did not clear UI: %#v, %v", data, err)
	}
	long := strings.Repeat("x", 32<<10)
	driver.handleUpdate(request, Adapter{RuntimeID: "codex", Version: "test"}, acp.SessionNotification{SessionId: "s", Update: acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{Content: acp.TextBlock(long)}}})
	if err := json.Unmarshal(events[len(events)-1].Data, &data); err != nil || len(data.Message.Content) != 1 || data.Message.Content[0].Text != long {
		t.Fatal("message snapshot was truncated by generic event metadata budget")
	}
}
