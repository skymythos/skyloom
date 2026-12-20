package remotetask

import (
	"encoding/json"
	"fmt"
	"reflect"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func restoreArchiveSnapshot(raw json.RawMessage, body []byte) (json.RawMessage, error) {
	var data map[string]json.RawMessage
	var stub, full contentv1.Snapshot
	if json.Unmarshal(raw, &data) != nil || json.Unmarshal(data["message"], &stub) != nil || json.Unmarshal(body, &full) != nil || !archiveSnapshotMatches(stub, full, len(body)) {
		return nil, ErrRuntimeArchiveInvalid
	}
	data["message"] = append(json.RawMessage(nil), body...)
	return json.Marshal(data)
}

func archiveSnapshotMatches(stub, full contentv1.Snapshot, size int) bool {
	return stub.ContentRef != nil && int64(size) == stub.ContentRef.Size && full.ContentRef == nil && full.Content != nil && full.ID == stub.ID && full.Role == stub.Role && full.ContentRevision == stub.ContentRevision
}

type archiveContentKey struct {
	node, session       string
	attempt, generation int
}

type archiveContentState struct {
	id       string
	revision uint64
	native   bool
	composer chatcontent.Composer
}

type archiveEventData struct {
	Message       *contentv1.Snapshot `json:"message"`
	UIArtifact    json.RawMessage     `json:"uiArtifact"`
	ResultPresent bool                `json:"resultPresent"`
}

type archiveContentProjector struct {
	taskID     string
	generation int
	states     map[archiveContentKey]*archiveContentState
	indexes    map[string]int
	messages   []taskcontract.ArchivedMessage
}

func archiveFormalMessages(taskID string, events []TaskEvent) []taskcontract.ArchivedMessage {
	p := archiveContentProjector{taskID: taskID, generation: 1, states: make(map[archiveContentKey]*archiveContentState), indexes: make(map[string]int), messages: []taskcontract.ArchivedMessage{}}
	for _, event := range events {
		p.add(event)
	}
	return p.messages
}

func (p *archiveContentProjector) add(event TaskEvent) {
	if event.Snapshot != nil && event.Snapshot.ExecutionGeneration > 0 {
		p.generation = event.Snapshot.ExecutionGeneration
	}
	key := archiveContentKey{event.WorkNodeID, event.SessionID, event.Attempt, p.generation}
	switch event.Type {
	case "session.turn.started":
		delete(p.states, key)
		return
	case "session.user_message":
		delete(p.states, key)
		p.messages = append(p.messages, taskcontract.ArchivedMessage{ID: fmt.Sprintf("%s:%d", p.taskID, event.Seq), Sequence: event.Seq, Role: "user", WorkNodeID: event.WorkNodeID, SessionID: event.SessionID, Attempt: event.Attempt, ExecutionGeneration: p.generation, Text: event.Message, Content: chatcontent.FromResult(event.Message, nil), ContentRevision: 1, At: event.At})
		return
	case "session.assistant_message", "session.tool.completed", "session.tool.failed":
	default:
		return
	}
	state := p.states[key]
	if state == nil {
		state = &archiveContentState{id: fmt.Sprintf("legacy:%s:%s:%d:%s:%d", p.taskID, event.WorkNodeID, event.Attempt, event.SessionID, event.Seq)}
		p.states[key] = state
	}
	if snapshot := archiveEventMessage(event, state); snapshot != nil {
		p.upsert(event, snapshot)
	}
}

func (p *archiveContentProjector) upsert(event TaskEvent, snapshot *contentv1.Snapshot) {
	index, found := p.indexes[snapshot.ID]
	if !found {
		index = len(p.messages)
		p.indexes[snapshot.ID] = index
		p.messages = append(p.messages, taskcontract.ArchivedMessage{ID: snapshot.ID, Sequence: event.Seq, Role: "assistant", WorkNodeID: event.WorkNodeID, SessionID: event.SessionID, Attempt: event.Attempt, ExecutionGeneration: p.generation, At: event.At})
	}
	if snapshot.ContentRevision < p.messages[index].ContentRevision {
		return
	}
	p.messages[index].Content = chatcontent.Clone(snapshot.Content)
	p.messages[index].ContentRevision = snapshot.ContentRevision
	p.messages[index].Text = chatcontent.Text(snapshot.Content)
}

func archiveEventMessage(event TaskEvent, state *archiveContentState) *contentv1.Snapshot {
	var data archiveEventData
	_ = json.Unmarshal(event.Data, &data)
	if data.Message != nil && data.Message.ID != "" && data.Message.Role == "assistant" {
		state.native = true
		return data.Message
	}
	if state.native {
		return nil
	}
	before := state.composer.Parts()
	switch event.Type {
	case "session.assistant_message":
		state.composer.AppendText(event.Message)
	case "session.tool.completed":
		updateArchiveTool(state, event, data)
	case "session.tool.failed":
		state.composer.RemoveUI(event.ToolCallID)
	}
	parts := state.composer.Parts()
	if reflect.DeepEqual(before, parts) {
		return nil
	}
	state.revision++
	return &contentv1.Snapshot{ID: state.id, Role: "assistant", Content: parts, ContentRevision: state.revision}
}

func updateArchiveTool(state *archiveContentState, event TaskEvent, data archiveEventData) {
	if !data.ResultPresent && len(data.UIArtifact) == 0 && event.Message == "" && event.Content == nil {
		return
	}
	if !state.composer.Present(event.ToolCallID, data.UIArtifact) {
		state.composer.RemoveUI(event.ToolCallID)
	}
}
