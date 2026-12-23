package managedrunner

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	acp "github.com/coder/acp-go-sdk"
)

func (s *nodeProjectionState) resetTurnContent(taskID, nodeID string, attempt int, seq uint64) {
	s.composer = &chatcontent.Composer{}
	s.messageID = fmt.Sprintf("%s:%s:%d:%d", taskID, nodeID, attempt, seq)
	s.revision = 0
}

func (s *nodeProjectionState) ensureContent(taskID, nodeID string, attempt int, seq uint64) {
	if s.composer == nil {
		s.resetTurnContent(taskID, nodeID, attempt, seq)
	}
}

func (s *nodeProjectionState) appendAssistantText(taskID, nodeID string, attempt int, seq uint64, text string) *contentv1.Snapshot {
	s.ensureContent(taskID, nodeID, attempt, seq)
	before := s.composer.Parts()
	s.composer.AppendText(text)
	return s.nextSnapshot(before)
}

func (s *nodeProjectionState) applyToolUI(taskID, nodeID string, attempt int, seq uint64, toolID string, failed bool, uiArtifact json.RawMessage) *contentv1.Snapshot {
	s.ensureContent(taskID, nodeID, attempt, seq)
	before := s.composer.Parts()
	if failed || !s.composer.Present(toolID, uiArtifact) {
		s.composer.RemoveUI(toolID)
	}
	return s.nextSnapshot(before)
}

func (s *nodeProjectionState) nextSnapshot(before []contentv1.Part) *contentv1.Snapshot {
	parts := s.composer.Parts()
	if reflect.DeepEqual(before, parts) {
		return nil
	}
	s.revision++
	return &contentv1.Snapshot{
		ID:              s.messageID,
		Role:            "assistant",
		Text:            chatcontent.Text(parts),
		Content:         parts,
		ContentRevision: s.revision,
	}
}

func projectSessionNotification(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	state *nodeProjectionState,
	params json.RawMessage,
) (runnerport.Event, bool) {
	var notif acp.SessionNotification
	if json.Unmarshal(params, &notif) != nil {
		return runnerport.Event{}, false
	}
	if notif.SessionId != "" {
		state.sessionID = string(notif.SessionId)
	}
	u := notif.Update
	switch {
	case u.UserMessageChunk != nil:
		return projectUserChunk(taskID, nodeID, attempt, rec, state, u.UserMessageChunk)
	case u.AgentMessageChunk != nil:
		return projectAgentChunk(taskID, nodeID, attempt, rec, state, u.AgentMessageChunk), true
	case u.AgentThoughtChunk != nil:
		return projectThoughtChunk(taskID, nodeID, attempt, rec, state, u.AgentThoughtChunk), true
	case u.ToolCall != nil:
		return projectToolStart(taskID, nodeID, attempt, rec, state, u.ToolCall), true
	case u.ToolCallUpdate != nil:
		return projectToolUpdate(taskID, nodeID, attempt, rec, state, u.ToolCallUpdate), true
	default:
		return projectMetaNotification(taskID, nodeID, attempt, rec, state, u)
	}
}

func projectUserChunk(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	state *nodeProjectionState,
	chunk *acp.SessionUpdateUserMessageChunk,
) (runnerport.Event, bool) {
	text := acpContentBlockText(chunk.Content)
	if state.sawPrompt && strings.TrimSpace(text) == strings.TrimSpace(state.lastPrompt) {
		return runnerport.Event{}, false
	}
	state.sawPrompt = true
	state.lastPrompt = text
	return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
		SchemaVersion: 1,
		EventType:     "session.user_message",
		SessionID:     state.sessionID,
		Message:       text,
		DataJSON:      marshalChunkData("user", chunk.MessageId, chunk.Content, nil),
	}), true
}

func projectAgentChunk(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	state *nodeProjectionState,
	chunk *acp.SessionUpdateAgentMessageChunk,
) runnerport.Event {
	text := acpContentBlockText(chunk.Content)
	snapshot := state.appendAssistantText(taskID, nodeID, attempt, rec.Seq, text)
	return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
		SchemaVersion: 1,
		EventType:     "session.assistant_message",
		SessionID:     state.sessionID,
		Message:       text,
		Runtime:       state.runtimeID,
		AgentName:     runtimeAgentLabel(state.runtimeID),
		DataJSON:      marshalChunkData("assistant", chunk.MessageId, chunk.Content, snapshot),
	})
}

func projectThoughtChunk(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	state *nodeProjectionState,
	chunk *acp.SessionUpdateAgentThoughtChunk,
) runnerport.Event {
	return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
		SchemaVersion: 1,
		EventType:     "session.reasoning",
		SessionID:     state.sessionID,
		Message:       acpContentBlockText(chunk.Content),
		DataJSON:      marshalChunkData("reasoning", chunk.MessageId, chunk.Content, nil),
	})
}

func projectToolStart(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	state *nodeProjectionState,
	tc *acp.SessionUpdateToolCall,
) runnerport.Event {
	return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
		SchemaVersion: 1,
		EventType:     "session.tool.started",
		SessionID:     state.sessionID,
		ToolCallID:    string(tc.ToolCallId),
		ToolName:      tc.Title,
		Summary:       tc.Title,
		Message:       formatToolJSON(map[string]any{"input": tc.RawInput}, tc.RawInput == nil),
		DataJSON:      marshalEventData(map[string]any{"kind": "tool", "toolKind": tc.Kind, "status": tc.Status, "locations": tc.Locations}),
	})
}

func projectToolUpdate(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	state *nodeProjectionState,
	upd *acp.SessionToolCallUpdate,
) runnerport.Event {
	evType := mapToolCallStatus(upd.Status)
	var title string
	if upd.Title != nil {
		title = *upd.Title
	}
	data := map[string]any{"kind": "tool", "toolKind": upd.Kind, "status": upd.Status, "locations": upd.Locations}
	if upd.RawOutput != nil || len(upd.Content) > 0 {
		data["resultPresent"] = true
	}
	ui := extractUIArtifact(upd.Content, upd.RawOutput)
	if len(ui) > 0 {
		data["uiArtifact"] = ui
	}
	if evType == "session.tool.completed" || evType == "session.tool.failed" {
		if snap := state.applyToolUI(taskID, nodeID, attempt, rec.Seq, string(upd.ToolCallId), evType == "session.tool.failed", ui); snap != nil {
			data["message"] = snap
		}
	}
	return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
		SchemaVersion: 1,
		EventType:     evType,
		SessionID:     state.sessionID,
		ToolCallID:    string(upd.ToolCallId),
		ToolName:      title,
		Summary:       title,
		Message:       formatToolJSON(map[string]any{"content": upd.Content, "output": upd.RawOutput}, len(upd.Content) == 0 && upd.RawOutput == nil),
		DataJSON:      marshalEventData(data),
	})
}

func projectMetaNotification(
	taskID, nodeID string,
	attempt int,
	rec transcriptstore.EventRecord,
	state *nodeProjectionState,
	u acp.SessionUpdate,
) (runnerport.Event, bool) {
	switch {
	case u.Plan != nil:
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1, EventType: "session.plan.updated", SessionID: state.sessionID,
			Summary:  fmt.Sprintf("%d plan entries", len(u.Plan.Entries)),
			DataJSON: marshalEventData(map[string]any{"kind": "plan", "entries": u.Plan.Entries}),
		}), true
	case u.PlanUpdate != nil:
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1, EventType: "session.plan.updated", SessionID: state.sessionID,
			DataJSON: marshalEventData(map[string]any{"kind": "plan", "plan": u.PlanUpdate.Plan}),
		}), true
	case u.PlanRemoved != nil:
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1, EventType: "session.plan.removed", SessionID: state.sessionID,
			Summary: string(u.PlanRemoved.Id),
		}), true
	case u.UsageUpdate != nil:
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1, EventType: "session.context.updated", SessionID: state.sessionID,
			DataJSON: marshalEventData(map[string]any{"kind": "context", "used": u.UsageUpdate.Used, "size": u.UsageUpdate.Size, "modelId": state.modelID}),
		}), true
	case u.CurrentModeUpdate != nil:
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1, EventType: "session.mode.updated", SessionID: state.sessionID,
			Summary: string(u.CurrentModeUpdate.CurrentModeId),
		}), true
	case u.ConfigOptionUpdate != nil:
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1, EventType: "session.config.updated", SessionID: state.sessionID,
		}), true
	case u.AvailableCommandsUpdate != nil:
		return newSessionRunnerEvent(taskID, nodeID, attempt, rec, runnerport.SessionEvent{
			SchemaVersion: 1, EventType: "session.commands.updated", SessionID: state.sessionID,
		}), true
	default:
		return runnerport.Event{}, false
	}
}

func mapToolCallStatus(status *acp.ToolCallStatus) string {
	if status == nil {
		return "session.tool.updated"
	}
	switch *status {
	case acp.ToolCallStatusCompleted:
		return "session.tool.completed"
	case acp.ToolCallStatusFailed:
		return "session.tool.failed"
	default:
		return "session.tool.updated"
	}
}

func marshalChunkData(role string, messageID *string, block acp.ContentBlock, snapshot *contentv1.Snapshot) []byte {
	data := map[string]any{"kind": "message", "role": role, "contentType": acpContentBlockType(block)}
	if messageID != nil {
		data["messageId"] = *messageID
	}
	if snapshot != nil {
		data["message"] = snapshot
	}
	return marshalEventData(data)
}

func marshalEventData(value map[string]any) []byte {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	if len(encoded) > 16<<10 {
		delete(value, "message")
		encoded, err = json.Marshal(value)
		if err != nil || len(encoded) > 16<<10 {
			encoded, _ = json.Marshal(map[string]any{"kind": value["kind"], "truncated": true})
		}
	}
	return encoded
}

func acpContentBlockText(content acp.ContentBlock) string {
	switch {
	case content.Text != nil:
		return content.Text.Text
	case content.Image != nil:
		return fmt.Sprintf("[%s image · %d encoded bytes]", content.Image.MimeType, len(content.Image.Data))
	case content.Audio != nil:
		return fmt.Sprintf("[%s audio · %d encoded bytes]", content.Audio.MimeType, len(content.Audio.Data))
	case content.ResourceLink != nil:
		return fmt.Sprintf("[%s](%s)", content.ResourceLink.Name, content.ResourceLink.Uri)
	case content.Resource != nil:
		encoded, _ := json.Marshal(content.Resource.Resource)
		return string(encoded)
	default:
		return "[unsupported ACP content]"
	}
}

func acpContentBlockType(content acp.ContentBlock) string {
	switch {
	case content.Text != nil:
		return "text"
	case content.Image != nil:
		return "image"
	case content.Audio != nil:
		return "audio"
	case content.ResourceLink != nil:
		return "resource_link"
	case content.Resource != nil:
		return "resource"
	default:
		return "unknown"
	}
}

func formatToolJSON(payload map[string]any, empty bool) string {
	if empty {
		return ""
	}
	encoded, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return ""
	}
	return string(encoded)
}

func extractUIArtifact(content []acp.ToolCallContent, output any) json.RawMessage {
	if artifact := parseFusionUIArtifact(output); len(artifact) > 0 {
		return artifact
	}
	for _, item := range content {
		if item.Content == nil || item.Content.Content.Text == nil {
			continue
		}
		if artifact := parseFusionUIArtifact(item.Content.Content.Text.Text); len(artifact) > 0 {
			return artifact
		}
	}
	return nil
}

func parseFusionUIArtifact(candidate any) json.RawMessage {
	var raw []byte
	if encoded, ok := candidate.(string); ok {
		raw = []byte(encoded)
	} else {
		raw, _ = json.Marshal(candidate)
	}
	if len(raw) == 0 || len(raw) > 64<<10 {
		return nil
	}
	var env map[string]json.RawMessage
	if json.Unmarshal(raw, &env) != nil {
		return nil
	}
	var ver string
	if json.Unmarshal(env["schemaVersion"], &ver) != nil || ver != contentv1.FusionUIFormat {
		return nil
	}
	return json.RawMessage(raw)
}

func promptFailureSummary(meta map[string]any) string {
	jb, _ := meta["jetbrains"].(map[string]any)
	air, _ := jb["air"].(map[string]any)
	failure, _ := air["sessionFailure"].(map[string]any)
	if len(failure) == 0 {
		return ""
	}
	phase, _ := failure["phase"].(string)
	if strings.EqualFold(strings.TrimSpace(phase), "cleared") || strings.EqualFold(strings.TrimSpace(phase), "resolved") {
		return ""
	}
	msg, _ := failure["safeMessage"].(string)
	title, _ := failure["title"].(string)
	if summary := firstNonEmptyString(msg, title); summary != "" {
		return summary
	}
	if strings.EqualFold(strings.TrimSpace(phase), "active") {
		return "ACP reported active session failure"
	}
	return ""
}
