package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

// applySegmentTool 将工具身份固定在首次出现的输入区间；迟到快照不能把内部结果搬到公开回复。
func applySegmentTool(content *chatcontent.Composer, owners map[string]string, inputID string, event native.Event) {
	if event.Kind != "tool" || event.ToolID == "" {
		return
	}
	owner, known := owners[event.ToolID]
	if !known {
		owner = inputID
		owners[event.ToolID] = owner
	}
	if owner != inputID {
		return
	}
	if event.Status == "failed" {
		content.RemoveUI(event.ToolID)
		return
	}
	if event.Status != "completed" {
		return
	}
	applyCompletedTool(content, event.ToolID, event.Data)
}

func applyCompletedTool(content *chatcontent.Composer, toolID string, raw json.RawMessage) {
	var data map[string]json.RawMessage
	if json.Unmarshal(raw, &data) != nil {
		return
	}
	candidate, explicit := data["uiArtifact"]
	if !explicit {
		if data["content"] != nil || data["rawContent"] != nil || data["diffs"] != nil {
			content.RemoveUI(toolID)
		}
		return
	}
	if !content.Present(toolID, candidate) {
		content.RemoveUI(toolID)
	}
}

func nativeSegmentID(turn, inputID string) string {
	if inputID == "" {
		return turn + "-reply"
	}
	return "main-reply-" + digest([]string{turn, inputID})
}

func liveNativeMessage(ctx context.Context, tx *sql.Tx, conv string, turn *api.Turn, segment mainInputSegment) error {
	if turn.Status != "running" || segment.content == nil {
		return nil
	}
	return writeNativeSegment(ctx, tx, conv, turn, segment, time.Now().UTC())
}

// writeNativeSegment 复用已存在的旧分段身份；升级后的续跑不复制或覆盖其它输入的回复。
func writeNativeSegment(ctx context.Context, tx *sql.Tx, conv string, turn *api.Turn, segment mainInputSegment, now time.Time) error {
	var sourceRaw []byte
	if err := tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, turn.MessageID, conv).Scan(&sourceRaw); err != nil {
		return err
	}
	var source api.Message
	if err := json.Unmarshal(sourceRaw, &source); err != nil {
		return err
	}
	m := nativeSegmentMessage(*turn, source, segment, now)
	var existingRaw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE conversation=? AND json_extract(document,'$.turnId')=? AND json_extract(document,'$.role')='assistant' AND COALESCE(json_extract(document,'$.inputId'),'')=? ORDER BY ordinal,id LIMIT 1`, conv, turn.ID, segment.inputID).Scan(&existingRaw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var existing api.Message
		if err = json.Unmarshal(existingRaw, &existing); err != nil {
			return err
		}
		m.ID = existing.ID
	}
	inputMessage := turn.MessageID
	if segment.inputID != "" {
		inputMessage = segment.inputID
	}
	var ordinal int64
	if err = tx.QueryRowContext(ctx, `SELECT ordinal+1 FROM messages WHERE id=? AND conversation=?`, inputMessage, conv).Scan(&ordinal); err != nil {
		return err
	}
	return writeMessageUpdate(ctx, tx, turn, m, ordinal, now)
}

func nativeSegmentMessage(turn api.Turn, source api.Message, segment mainInputSegment, now time.Time) api.Message {
	m := api.Message{ID: nativeSegmentID(turn.ID, segment.inputID), ConversationID: turn.ConversationID, TurnID: turn.ID, Role: "assistant", Text: segment.text, Content: segment.content, InputID: segment.inputID, NativeSequence: segment.sequence, CreatedAt: now, DeliveredAt: &now}
	if source.Action == projectThreadCoordinationAction {
		m.Action = projectThreadCoordinationAction
	}
	if source.Action == "role_agent_dispatch" && source.Recipient != nil {
		m.Action, m.Sender = "role_agent_result", source.Recipient
	}
	if segment.inputID != "" {
		m.Action = "main_input_reply"
	}
	return m
}

// writeMessageUpdate 在正文写入的同一事务追加权威消息快照；版本只随真实写入递增。
func writeMessageUpdate(ctx context.Context, tx *sql.Tx, turn *api.Turn, message api.Message, ordinal int64, now time.Time) error {
	var raw []byte
	var existingOrdinal int64
	err := tx.QueryRowContext(ctx, `SELECT ordinal,document FROM messages WHERE id=? AND conversation=?`, message.ID, message.ConversationID).Scan(&existingOrdinal, &raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	message.ContentRevision = 1
	if err == nil {
		ordinal = existingOrdinal
		var previous api.Message
		if err = json.Unmarshal(raw, &previous); err != nil {
			return err
		}
		message.ContentRevision = previous.ContentRevision
		message.CreatedAt, message.DeliveredAt = previous.CreatedAt, previous.DeliveredAt
		if message.NativeSequence == 0 {
			message.NativeSequence = previous.NativeSequence
		}
		comparison := message
		comparison.NativeSequence = previous.NativeSequence
		comparison.Ordinal = previous.Ordinal
		if digest(comparison) == digest(previous) {
			return nil
		}
		message.ContentRevision = previous.ContentRevision + 1
	}
	message.Ordinal = ordinal
	if _, err = tx.ExecContext(ctx, `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET document=excluded.document`, message.ID, message.ConversationID, encode(message), ordinal); err != nil {
		return err
	}
	e := api.Event{TurnID: turn.ID, Sequence: turn.NextEventSequence, Type: "message.updated", Data: encode(struct {
		Message api.Message `json:"message"`
	}{message}), OccurredAt: now}
	if _, err = appendEvent(ctx, tx, message.ConversationID, e); err != nil {
		return err
	}
	turn.NextEventSequence++
	return nil
}

func textContent(text string) []contentv1.Part {
	var content chatcontent.Composer
	content.AppendText(text)
	return content.Parts()
}

// replaceMessageText 保留这位已绑定作者的 UI，以最终输出替换临时文字。
func replaceMessageText(parts []contentv1.Part, text string) []contentv1.Part {
	if chatcontent.Text(parts) == text {
		return chatcontent.Clone(parts)
	}
	return chatcontent.FromResult(text, chatcontent.Artifacts(parts))
}

// projectLegacyMessageContent 只在读取边界补旧合同；不写库、不改变历史消息身份或作者。
func projectLegacyMessageContent(detail *api.Detail) error {
	frames := map[string][]native.Event{}
	for _, event := range detail.Events {
		if event.Type != "agent.acp" {
			continue
		}
		var frame native.Event
		if err := json.Unmarshal(event.Data, &frame); err != nil {
			return err
		}
		frames[event.TurnID] = append(frames[event.TurnID], frame)
	}
	for i := range detail.Messages {
		message := &detail.Messages[i]
		if message.Content != nil || message.ContentRevision > 0 {
			continue
		}
		message.Content = legacyMessageParts(*message, frames[message.TurnID])
	}
	return nil
}

func projectLegacyLiveMessages(ctx context.Context, tx *sql.Tx, detail *api.Detail) error {
	for _, turn := range detail.Turns {
		segment, err := legacyLiveSegment(ctx, tx, turn)
		if err != nil {
			return err
		}
		if segment.content == nil {
			continue
		}
		source, inputIndex, exists := legacyLivePosition(detail.Messages, turn, segment.inputID)
		if exists || source.ID == "" || inputIndex < 0 {
			continue
		}
		message := nativeSegmentMessage(turn, source, segment, turn.UpdatedAt)
		if detail.Messages[inputIndex].Ordinal > 0 {
			message.Ordinal = detail.Messages[inputIndex].Ordinal + 1
		}
		message.ContentRevision = 0
		detail.Messages = append(detail.Messages, api.Message{})
		copy(detail.Messages[inputIndex+2:], detail.Messages[inputIndex+1:])
		detail.Messages[inputIndex+1] = message
	}
	return nil
}

func legacyLiveSegment(ctx context.Context, tx *sql.Tx, turn api.Turn) (mainInputSegment, error) {
	if turn.Status != "running" {
		return mainInputSegment{}, nil
	}
	last, err := lastNativeSequence(ctx, tx, turn.ConversationID, turn.ID)
	if err != nil || last == 0 {
		return mainInputSegment{}, err
	}
	return inputSegment(ctx, tx, turn.ConversationID, turn.ID, last+1)
}

func legacyLivePosition(messages []api.Message, turn api.Turn, inputID string) (source api.Message, inputIndex int, exists bool) {
	inputIndex = -1
	inputMessageID := turn.MessageID
	if inputID != "" {
		inputMessageID = inputID
	}
	for index, message := range messages {
		if message.ID == turn.MessageID {
			source = message
		}
		if message.ID == inputMessageID {
			inputIndex = index
		}
		if message.Role == "assistant" && message.TurnID == turn.ID && message.InputID == inputID {
			exists = true
		}
	}
	return source, inputIndex, exists
}

func legacyMessageParts(message api.Message, frames []native.Event) []contentv1.Part {
	if message.Role != "assistant" || len(frames) == 0 {
		return textContent(message.Text)
	}
	var projection nativeSegmentProjection
	for _, frame := range frames {
		if message.NativeSequence > 0 && frame.Sequence > message.NativeSequence {
			break
		}
		projection.append(frame)
	}
	segment := projection.snapshot()
	// 旧记录缺少区间证明时不把其它输入的 UI 归入这条消息。
	if segment.inputID != message.InputID {
		return textContent(message.Text)
	}
	return replaceMessageText(segment.content, message.Text)
}
