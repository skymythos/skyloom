package acpdriver

import (
	"encoding/json"
	"reflect"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/google/uuid"
)

type taskContentKey struct {
	task, node, session string
	attempt             int
}

type taskContent struct {
	id       string
	revision uint64
	composer chatcontent.Composer
}

func contentKey(request dagrun.StageRequest, session string) taskContentKey {
	return taskContentKey{request.TaskID, request.Stage.ID, session, request.Attempt}
}

func (d *Driver) startTaskContent(request dagrun.StageRequest, session string) {
	d.contentMu.Lock()
	defer d.contentMu.Unlock()
	if d.content == nil {
		d.content = make(map[taskContentKey]*taskContent)
	}
	d.content[contentKey(request, session)] = &taskContent{id: uuid.NewString()}
}

func (d *Driver) forgetTaskContent(request dagrun.StageRequest, session string) {
	d.contentMu.Lock()
	defer d.contentMu.Unlock()
	delete(d.content, contentKey(request, session))
}

// composeTaskContent 在同一 turn 内按事件顺序组合正文；调用方持有 contentMu。
func (d *Driver) composeTaskContent(request dagrun.StageRequest, event *dagrun.Event) *dagrun.Event {
	if event.Type != "session.assistant_message" && event.Type != "session.tool.completed" && event.Type != "session.tool.failed" {
		return nil
	}
	if d.content == nil {
		d.content = make(map[taskContentKey]*taskContent)
	}
	key := contentKey(request, event.SessionID)
	state := d.content[key]
	if state == nil {
		state = &taskContent{id: uuid.NewString()}
		d.content[key] = state
	}
	before := state.composer.Parts()
	updateTaskComposer(state, event)
	parts := state.composer.Parts()
	if reflect.DeepEqual(before, parts) {
		return nil
	}
	state.revision++
	snapshot := contentv1.Snapshot{ID: state.id, Role: "assistant", Text: chatcontent.Text(parts), Content: parts, ContentRevision: state.revision}
	event.Data = attachTaskMessage(event.Data, snapshot)
	if event.Type == "session.assistant_message" {
		return nil
	}
	message := *event
	message.Type, message.Message, message.ToolCallID, message.ToolName, message.Summary = "session.assistant_message", "", "", "", ""
	message.Data = attachTaskMessage(eventData(map[string]any{"kind": "message", "role": "assistant", "contentType": "mixed", "contentRole": "response", "contentSource": "assistant_history"}), snapshot)
	return &message
}

func updateTaskComposer(state *taskContent, event *dagrun.Event) {
	switch event.Type {
	case "session.assistant_message":
		state.composer.AppendText(event.Message)
	case "session.tool.completed":
		updateTaskTool(state, event)
	case "session.tool.failed":
		state.composer.RemoveUI(event.ToolCallID)
	}
}

func updateTaskTool(state *taskContent, event *dagrun.Event) {
	var data struct {
		UIArtifact    json.RawMessage `json:"uiArtifact"`
		ResultPresent bool            `json:"resultPresent"`
	}
	if json.Unmarshal(event.Data, &data) != nil {
		return
	}
	if !data.ResultPresent && len(data.UIArtifact) == 0 && event.Message == "" {
		return
	}
	if !state.composer.Present(event.ToolCallID, data.UIArtifact) {
		state.composer.RemoveUI(event.ToolCallID)
	}
}

func attachTaskMessage(raw json.RawMessage, snapshot contentv1.Snapshot) json.RawMessage {
	var data map[string]json.RawMessage
	if json.Unmarshal(raw, &data) != nil || data == nil {
		data = make(map[string]json.RawMessage)
	}
	data["message"], _ = json.Marshal(snapshot)
	encoded, _ := json.Marshal(data)
	return encoded
}
