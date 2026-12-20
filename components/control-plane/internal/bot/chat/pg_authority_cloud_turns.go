package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	chatcontentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

func (r *LocalConversationRepository) executeCloudTurnLifecycle(
	ctx context.Context,
	conv Conversation,
	msg Message,
	turn Turn,
	prepared native.RunRequest,
) {
	now := time.Now().UTC()
	turn.Status = TurnRunning
	turn.Revision++
	turn.UpdatedAt = now
	if err := upsertPGTurn(ctx, r.pgAuthority, turn); err != nil {
		slog.Warn("持久化云端运行中回合出错", "turnId", turn.ID, "error", err)
	}
	_, _ = r.appendPGEvent(ctx, conv.UserID, conv.ID, Event{
		TurnID: turn.ID, Sequence: 2, Type: EventTurnRunning,
		Data: json.RawMessage(`{"status":"running"}`), OccurredAt: now,
	})
	var eventSeq uint64 = 2
	onEvent := func(evCtx context.Context, kind EventType, data json.RawMessage) {
		eventSeq++
		_, _ = r.appendPGEvent(evCtx, conv.UserID, conv.ID, Event{
			TurnID: turn.ID, Sequence: eventSeq, Type: kind, Data: data, OccurredAt: time.Now().UTC(),
		})
	}
	var memberContext string
	if detail, detailErr := loadPGConversationDetail(ctx, r.pgAuthority, conv); detailErr == nil {
		memberContext = MemberResultContext(detail)
	}
	res, err := r.cloudExecutor.ExecuteCloudTurn(ctx, CloudTurnRequest{
		Conversation: conv, Message: msg, Turn: turn, Prepared: prepared, MemberContext: memberContext, OnEvent: onEvent,
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		r.failPGCloudTurn(context.WithoutCancel(ctx), conv, turn, eventSeq+1, err)
		return
	}
	r.completePGCloudTurn(context.WithoutCancel(ctx), conv, turn, eventSeq+1, res.ReplyText)
}

func (r *LocalConversationRepository) completePGCloudTurn(ctx context.Context, conv Conversation, turn Turn, seq uint64, reply string) {
	if r.isPGConversationDeleted(ctx, conv.UserID, conv.ID) {
		return
	}
	now := time.Now().UTC()
	replyText := strings.TrimSpace(reply)
	msgID, err := newID("chat-message-")
	if err != nil {
		msgID = fmt.Sprintf("chat-message-%s-reply", turn.ID)
	}
	assistantMsg := Message{
		ID: msgID, ConversationID: conv.ID, TurnID: turn.ID, Role: "assistant",
		Text: replyText, Content: []chatcontentv1.Part{{Type: "text", Text: replyText}},
		ContentRevision: 1, CreatedAt: now,
	}
	if assistantMsg, err = r.appendPGMessage(ctx, conv, assistantMsg, now); err != nil {
		slog.Warn("持久化云端助手消息出错", "turnId", turn.ID, "error", err)
	}
	turn.Status = TurnSucceeded
	turn.Revision++
	turn.UpdatedAt = now
	turn.CompletedAt = &now
	if err := upsertPGTurn(ctx, r.pgAuthority, turn); err != nil {
		slog.Warn("持久化云端完成回合出错", "turnId", turn.ID, "error", err)
	}
	conv.UpdatedAt = now
	if err := upsertPGConversation(ctx, r.pgAuthority, conv, false); err != nil {
		slog.Warn("更新云端对话活跃时间出错", "conversationId", conv.ID, "error", err)
	}
	data, err := json.Marshal(struct {
		Message *Message `json:"message"`
		Status  string   `json:"status"`
	}{Message: &assistantMsg, Status: "succeeded"})
	if err != nil {
		slog.Warn("序列化云端回合完成事件失败", "turnId", turn.ID, "error", err)
	}
	_, _ = r.appendPGEvent(ctx, conv.UserID, conv.ID, Event{
		TurnID: turn.ID, Sequence: seq, Type: EventTurnSucceeded, Data: data, OccurredAt: now,
	})
}

func (r *LocalConversationRepository) failPGCloudTurn(ctx context.Context, conv Conversation, turn Turn, seq uint64, cause error) {
	if r.isPGConversationDeleted(ctx, conv.UserID, conv.ID) {
		return
	}
	now := time.Now().UTC()
	turn.Status = TurnFailed
	turn.Revision++
	turn.UpdatedAt = now
	turn.CompletedAt = &now
	turn.FailureCode = "cloud_runtime_failed"
	turn.FailureMessage = cause.Error()
	if err := upsertPGTurn(ctx, r.pgAuthority, turn); err != nil {
		slog.Warn("持久化云端失败回合出错", "turnId", turn.ID, "error", err)
	}
	conv.UpdatedAt = now
	if err := upsertPGConversation(ctx, r.pgAuthority, conv, false); err != nil {
		slog.Warn("更新云端失败对话活跃时间出错", "conversationId", conv.ID, "error", err)
	}
	data, err := json.Marshal(map[string]string{
		"status": "failed", "failureCode": turn.FailureCode, "failureMessage": turn.FailureMessage,
	})
	if err != nil {
		slog.Warn("序列化云端回合失败事件失败", "turnId", turn.ID, "error", err)
	}
	_, _ = r.appendPGEvent(ctx, conv.UserID, conv.ID, Event{
		TurnID: turn.ID, Sequence: seq, Type: EventTurnFailed, Data: data, OccurredAt: now,
	})
}

func (r *LocalConversationRepository) cancelPGTurn(ctx context.Context, user, ws, id, turnID string, revision uint64, now time.Time) (Turn, Event, error) {
	if entry, ok := r.cloudActive.Load(turnID); ok {
		entry.(activeCloudTurn).cancel()
	}
	turns, err := r.pgAuthority.ListTurns(ctx, user, id)
	if err != nil {
		return Turn{}, Event{}, mapPGAuthorityErr(err)
	}
	for _, raw := range turns {
		if raw.ID != turnID {
			continue
		}
		turn := decodePGTurn(raw)
		if turn.WorkspaceID != "" && turn.WorkspaceID != ws {
			return Turn{}, Event{}, ErrNotFound
		}
		if revision != 0 && turn.Revision != revision {
			return Turn{}, Event{}, ErrConflict
		}
		ts := utcTimeOrNow(now)
		turn.Status = TurnCanceled
		turn.Revision++
		turn.UpdatedAt = ts
		turn.CompletedAt = &ts
		if err := upsertPGTurn(ctx, r.pgAuthority, turn); err != nil {
			return Turn{}, Event{}, err
		}
		ev, err := r.appendPGEvent(ctx, user, id, Event{
			TurnID: turn.ID, Type: EventTurnCanceled,
			Data: json.RawMessage(`{"status":"canceled"}`), OccurredAt: ts,
		})
		return turn, ev, err
	}
	return Turn{}, Event{}, ErrNotFound
}

func (r *LocalConversationRepository) savePGIdempotency(ctx context.Context, ws, user, key string, accepted Acceptance) {
	if strings.TrimSpace(key) == "" {
		return
	}
	raw, err := json.Marshal(accepted)
	if err != nil {
		return
	}
	if err := r.pgAuthority.UpsertAuxiliary(ctx, conversationpg.AuxiliaryRecord{
		UserID: user, WorkspaceID: ws, TableKind: pgAuxKindIdempotency,
		RecordID: ws + ":" + key, ParentID: accepted.Conversation.ID,
		Document: raw, UpdatedAt: time.Now().UTC(),
	}); err != nil {
		slog.Warn("保存幂等受理记录失败", "conversationId", accepted.Conversation.ID, "error", err)
	}
}

func isDefaultConversationTitle(value string) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed == "" || trimmed == "新会话" || strings.EqualFold(trimmed, "New chat") || strings.EqualFold(trimmed, "New conversation")
}

func deriveConversationTitleFromMessage(text string) string {
	cleaned := strings.TrimSpace(stripChatCapabilityLinks(text))
	if strings.HasPrefix(cleaned, "@") {
		if _, rest, ok := strings.Cut(cleaned, " "); ok && strings.TrimSpace(rest) != "" {
			cleaned = strings.TrimSpace(rest)
		}
	}
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(cleaned)
	if len(runes) <= 40 {
		return cleaned
	}
	return string(runes[:40])
}

func normalizePGConversationForAccept(q AcceptRequest, now time.Time) Conversation {
	conv := q.Conversation
	if conv.Type == "" {
		conv.Type = ConversationTypeAgentSession
	}
	if conv.ActionMode == "" {
		conv.ActionMode = ActionModeAutomatic
	}
	if conv.ActionModeRevision == 0 {
		conv.ActionModeRevision = 1
	}
	if conv.CreatedAt.IsZero() {
		conv.CreatedAt = now
	}
	if isDefaultConversationTitle(conv.Title) && (q.Message.Role == "" || q.Message.Role == "user") && strings.TrimSpace(q.Turn.RetrySourceTurnID) == "" {
		if derived := deriveConversationTitleFromMessage(q.Message.Text); derived != "" {
			conv.Title = derived
		}
	}
	conv.UpdatedAt = now
	return conv
}

func upsertPGConversation(ctx context.Context, store conversationpg.Store, conv Conversation, deleted bool) error {
	conv.RunningTurnCount = 0
	conv.LastTurnStatus = ""
	conv.ExecutionState = ""
	raw, err := json.Marshal(conv)
	if err != nil {
		return err
	}
	return mapPGAuthorityErr(store.UpsertConversation(ctx, conversationpg.Conversation{
		UserID: conv.UserID, WorkspaceID: conv.WorkspaceID, ID: conv.ID,
		Document: raw, Deleted: deleted, UpdatedAt: utcTimeOrNow(conv.UpdatedAt),
	}))
}

func upsertPGTurn(ctx context.Context, store conversationpg.Store, turn Turn) error {
	raw, err := json.Marshal(turn)
	if err != nil {
		return err
	}
	return mapPGAuthorityErr(store.UpsertTurn(ctx, conversationpg.Turn{
		UserID: turn.UserID, ID: turn.ID, ConversationID: turn.ConversationID,
		WorkspaceID: turn.WorkspaceID, Status: string(turn.Status), Document: raw,
		UpdatedAt: utcTimeOrNow(turn.UpdatedAt),
	}))
}

func mapPGAuthorityErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, conversationpg.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, conversationpg.ErrTurnActive):
		return ErrTurnActive
	case errors.Is(err, conversationpg.ErrInvalid):
		return ErrInvalid
	default:
		return err
	}
}

func utcTimeOrNow(ts time.Time) time.Time {
	if ts.IsZero() {
		return time.Now().UTC()
	}
	return ts.UTC()
}

func shouldUsePGAuthorityEnv() bool {
	return ShouldBypassSandboxWakeCache(os.LookupEnv)
}

type activeCloudTurn struct {
	conversationID string
	cancel         context.CancelFunc
}

func (r *LocalConversationRepository) cancelPGConversationCloudTurns(conversationID string) {
	r.cloudActive.Range(func(_, value any) bool {
		if entry, ok := value.(activeCloudTurn); ok && entry.conversationID == conversationID {
			entry.cancel()
		}
		return true
	})
}

func (r *LocalConversationRepository) isPGConversationDeleted(ctx context.Context, user, id string) bool {
	rec, err := r.pgAuthority.GetConversation(ctx, user, id)
	return errors.Is(err, conversationpg.ErrNotFound) || (err == nil && rec.Deleted)
}

func nextPGMessageOrdinal(existing []conversationpg.Message) int64 {
	var maxOrd int64
	for _, m := range existing {
		if m.Ordinal > maxOrd {
			maxOrd = m.Ordinal
		}
	}
	return maxOrd + 1
}
