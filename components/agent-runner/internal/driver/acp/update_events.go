package acpdriver

import (
	"encoding/json"
	"fmt"
	"time"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	acp "github.com/coder/acp-go-sdk"
)

func buildUpdateEvent(d *Driver, request dagrun.StageRequest, adapter Adapter, notification acp.SessionNotification) (dagrun.Event, bool) {
	update := notification.Update
	base := dagrun.Event{SchemaVersion: 1, TaskID: request.TaskID, WorkNodeID: request.Stage.ID, Attempt: request.Attempt, SessionID: string(notification.SessionId), Runtime: adapter.RuntimeID + "@" + adapter.Version, AgentName: agentName(adapter.RuntimeID)}
	if applyChunkUpdate(d, &base, update) || applyPlanOrModeUpdate(&base, update) {
		return base, true
	}
	switch {
	case update.ToolCall != nil:
		applyToolCallStart(&base, update.ToolCall)
	case update.ToolCallUpdate != nil:
		applyToolCallUpdate(&base, update.ToolCallUpdate)
	case update.SessionInfoUpdate != nil:
		base.Type = "session.info.updated"
		if update.SessionInfoUpdate.Title != nil {
			base.Summary = *update.SessionInfoUpdate.Title
		}
		base.Data = eventData(map[string]any{"kind": "session_info", "title": update.SessionInfoUpdate.Title, "updatedAt": update.SessionInfoUpdate.UpdatedAt})
	case update.UsageUpdate != nil:
		applyUsageUpdate(d, &base, request, update.UsageUpdate)
	default:
		return dagrun.Event{}, false
	}
	return base, true
}

func applyChunkUpdate(d *Driver, base *dagrun.Event, update acp.SessionUpdate) bool {
	switch {
	case update.UserMessageChunk != nil:
		base.Type = "session.user_message"
		base.Message = contentBlockText(update.UserMessageChunk.Content)
		base.Data = messageEventData("user", update.UserMessageChunk.MessageId, update.UserMessageChunk.Content)
		return true
	case update.AgentMessageChunk != nil:
		base.Type = "session.assistant_message"
		base.ModelCallID = d.sessionLastModelCallID(base.SessionID)
		base.Message = contentBlockText(update.AgentMessageChunk.Content)
		base.Data = messageEventData("assistant", update.AgentMessageChunk.MessageId, update.AgentMessageChunk.Content)
		return true
	case update.AgentThoughtChunk != nil:
		base.Type = "session.reasoning"
		base.Message = contentBlockText(update.AgentThoughtChunk.Content)
		base.Data = messageEventData("reasoning", update.AgentThoughtChunk.MessageId, update.AgentThoughtChunk.Content)
		return true
	default:
		return false
	}
}

func applyPlanOrModeUpdate(base *dagrun.Event, update acp.SessionUpdate) bool {
	switch {
	case update.Plan != nil:
		base.Type = "session.plan.updated"
		base.Summary = fmt.Sprintf("%d plan entries", len(update.Plan.Entries))
		base.Data = eventData(map[string]any{"kind": "plan", "entries": update.Plan.Entries})
		return true
	case update.PlanUpdate != nil:
		base.Type = "session.plan.updated"
		base.Data = eventData(map[string]any{"kind": "plan", "plan": update.PlanUpdate.Plan})
		return true
	case update.PlanRemoved != nil:
		base.Type = "session.plan.removed"
		base.Summary = string(update.PlanRemoved.Id)
		base.Data = eventData(map[string]any{"kind": "plan_removed", "id": update.PlanRemoved.Id})
		return true
	case update.AvailableCommandsUpdate != nil:
		base.Type = "session.commands.updated"
		base.Summary = fmt.Sprintf("%d commands", len(update.AvailableCommandsUpdate.AvailableCommands))
		base.Data = eventData(map[string]any{"kind": "commands", "commands": update.AvailableCommandsUpdate.AvailableCommands})
		return true
	case update.CurrentModeUpdate != nil:
		base.Type = "session.mode.updated"
		base.Summary = string(update.CurrentModeUpdate.CurrentModeId)
		base.Data = eventData(map[string]any{"kind": "mode", "modeId": update.CurrentModeUpdate.CurrentModeId})
		return true
	case update.ConfigOptionUpdate != nil:
		base.Type = "session.config.updated"
		base.Summary = fmt.Sprintf("%d configuration options", len(update.ConfigOptionUpdate.ConfigOptions))
		base.Data = eventData(map[string]any{"kind": "config", "options": update.ConfigOptionUpdate.ConfigOptions})
		return true
	default:
		return false
	}
}

func applyToolCallStart(base *dagrun.Event, call *acp.SessionUpdateToolCall) {
	base.Type = "session.tool.started"
	base.ToolCallID = string(call.ToolCallId)
	base.ToolName = call.Title
	base.Summary = call.Title
	base.Message = toolRequestMessage(call.RawInput)
	base.Data = eventData(map[string]any{"kind": "tool", "toolKind": call.Kind, "status": call.Status, "locations": call.Locations, "contentRole": "tool_request", "contentSource": "tool_request", "contentType": "application/json"})
}

func toolCallStatusType(status *acp.ToolCallStatus) string {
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

func applyToolCallUpdate(base *dagrun.Event, toolUpdate *acp.SessionToolCallUpdate) {
	base.ToolCallID = string(toolUpdate.ToolCallId)
	if toolUpdate.Title != nil {
		base.ToolName = *toolUpdate.Title
		base.Summary = *toolUpdate.Title
	}
	base.Type = toolCallStatusType(toolUpdate.Status)
	base.Message = toolResultMessage(toolUpdate.Content, toolUpdate.RawOutput)
	data := map[string]any{"kind": "tool", "toolKind": toolUpdate.Kind, "status": toolUpdate.Status, "locations": toolUpdate.Locations}
	if toolUpdate.RawOutput != nil || toolUpdate.Content != nil {
		data["resultPresent"] = true
	}
	if base.Type == "session.tool.completed" || base.Type == "session.tool.failed" {
		data["contentRole"] = "tool_result"
		data["contentSource"] = "tool_result"
		data["contentType"] = "application/json"
	}
	base.Data = eventData(data)
	if base.Type != "session.tool.completed" {
		return
	}
	artifact := sessionUIArtifact(toolUpdate.Content, toolUpdate.RawOutput)
	if artifact == nil {
		return
	}
	var persisted map[string]any
	_ = json.Unmarshal(base.Data, &persisted)
	persisted["uiArtifact"] = artifact
	base.Data, _ = json.Marshal(persisted)
}

func applyUsageUpdate(d *Driver, base *dagrun.Event, request dagrun.StageRequest, usageUpdate *acp.SessionUsageUpdate) {
	contextUsage := agentbotv1.ContextUsageFromMeta(usageUpdate.Used, usageUpdate.Size, usageUpdate.Meta, time.Now())
	contextData := map[string]any{"used": contextUsage.UsedTokens, "size": contextUsage.CapacityTokens, "modelId": request.Model.ModelID, "contextUsage": contextUsage, "breakdown": contextUsage.Breakdown}
	call, ok := parseCallUsage(usageUpdate, request.Model.Pricing)
	if !ok {
		base.Type = "session.context.updated"
		contextData["kind"] = "context"
		base.Data = eventData(contextData)
		return
	}
	base.Type = "session.usage"
	base.ModelCallID = fmt.Sprintf("%s:%d", base.SessionID, d.usageSequence.Add(1))
	d.rememberModelCallID(base.SessionID, base.ModelCallID)
	base.InputTokens, base.OutputTokens = call.normalized.Input, call.normalized.OutputTotal
	base.ReasoningTokens = call.raw.ReasoningTokens
	base.CacheReadTokens = call.raw.CacheReadTokens
	base.CacheWriteTokens = call.raw.CacheWriteTokens
	base.ProviderID = request.Model.ProviderID
	base.ModelID = request.Model.ModelID
	base.Cost = call.cost
	contextData["kind"] = "usage"
	contextData["scope"] = call.raw.Scope
	base.Data = eventData(contextData)
}

func contentBlockText(content acp.ContentBlock) string {
	if content.Text != nil {
		return content.Text.Text
	}
	if content.Image != nil {
		return fmt.Sprintf("[%s image · %d encoded bytes]", content.Image.MimeType, len(content.Image.Data))
	}
	if content.Audio != nil {
		return fmt.Sprintf("[%s audio · %d encoded bytes]", content.Audio.MimeType, len(content.Audio.Data))
	}
	if content.ResourceLink != nil {
		return fmt.Sprintf("[%s](%s)", content.ResourceLink.Name, content.ResourceLink.Uri)
	}
	if content.Resource != nil {
		encoded, _ := json.Marshal(content.Resource.Resource)
		return string(encoded)
	}
	return "[unsupported ACP content]"
}

func messageEventData(role string, messageID *string, content acp.ContentBlock) json.RawMessage {
	data := map[string]any{"kind": "message", "role": role, "contentType": contentBlockType(content)}
	switch role {
	case "assistant":
		data["contentRole"] = "response"
		data["contentSource"] = "assistant_history"
	case "user":
		// ACP adapters may echo the submitted prompt. The governed content
		// plane records the direct Prompt call instead, so this echo is not
		// mistaken for a second model input.
		data["contentRole"] = "prompt"
		data["contentSource"] = "session_echo"
	case "reasoning":
		data["contentSource"] = "session_reasoning"
	}
	if messageID != nil {
		data["messageId"] = *messageID
	}
	if content.Image != nil {
		data["mimeType"] = content.Image.MimeType
	}
	if content.Audio != nil {
		data["mimeType"] = content.Audio.MimeType
	}
	if content.ResourceLink != nil {
		data["resource"] = map[string]any{"name": content.ResourceLink.Name, "uri": content.ResourceLink.Uri}
	}
	return eventData(data)
}

func contentBlockType(content acp.ContentBlock) string {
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

func toolRequestMessage(rawInput any) string {
	if rawInput == nil {
		return ""
	}
	encoded, err := json.MarshalIndent(map[string]any{"input": rawInput}, "", "  ")
	if err != nil {
		return ""
	}
	return string(encoded)
}

func toolResultMessage(content []acp.ToolCallContent, rawOutput any) string {
	return toolContentMessage(content, "output", rawOutput)
}

func toolContentMessage(content []acp.ToolCallContent, field string, raw any) string {
	if len(content) == 0 && raw == nil {
		return ""
	}
	value := map[string]any{"content": content, field: raw}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return ""
	}
	return string(encoded)
}

func observationContentEvent(base dagrun.Event, role, source, contentType, messageID, body string) dagrun.Event {
	base.Type = "observation.content"
	base.Message = body
	base.Data = eventData(map[string]any{
		"kind": "observation_content", "contentRole": role, "contentSource": source,
		"contentType": contentType, "messageId": messageID,
	})
	return base
}

func eventData(value map[string]any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	if len(encoded) > 16<<10 {
		encoded, _ = json.Marshal(map[string]any{"kind": value["kind"], "truncated": true})
	}
	return encoded
}

func validUsage(values ...int64) bool {
	for _, value := range values {
		if value < 0 {
			return false
		}
	}
	return true
}

func sessionKey(taskID, workNodeID string) string { return taskID + "\x00" + workNodeID }

func agentName(id string) string {
	definition, ok := agentruntime.Get(id)
	if !ok {
		return "Claude Code"
	}
	return definition.Label
}
