package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (r *LocalConversationRepository) getPGConversationPage(
	ctx context.Context,
	user, workspace, id string,
	query api.HistoryQuery,
) (ConversationDetail, error) {
	detail, err := r.getPGConversationDetail(ctx, user, workspace, id)
	if err != nil {
		return ConversationDetail{}, err
	}
	detail = slicePGHistoryDetail(detail, query)
	marked := []Conversation{detail.Conversation}
	if err = r.markIMOrigins(ctx, user, workspace, marked); err != nil {
		return ConversationDetail{}, err
	}
	detail.Conversation = marked[0]
	return detail, nil
}

func (r *LocalConversationRepository) getPGConversationEventHistory(
	ctx context.Context,
	user, workspace, id string,
	query api.EventHistoryQuery,
) (api.EventHistoryPage, error) {
	detail, err := r.getPGConversationDetail(ctx, user, workspace, id)
	if err != nil {
		return api.EventHistoryPage{}, err
	}
	return legacyEventHistory(detail, query)
}

func slicePGHistoryDetail(detail ConversationDetail, query api.HistoryQuery) ConversationDetail {
	limit := query.Limit
	if limit <= 0 {
		limit = 50
	}
	total := len(detail.Messages)
	end := total
	if query.Before != nil {
		end = pgHistoryBeforeIndex(detail.Messages, query.Before)
	}
	start := max(0, end-limit)
	pageMsgs := detail.Messages[start:end]
	pageIDs := make([]string, 0, len(pageMsgs))
	for _, msg := range pageMsgs {
		pageIDs = append(pageIDs, msg.ID)
	}
	var snapshotCursor uint64
	for _, ev := range detail.Events {
		if ev.Cursor > snapshotCursor {
			snapshotCursor = ev.Cursor
		}
	}
	history := &api.HistoryMetadata{
		Version:          1,
		SnapshotCursor:   snapshotCursor,
		EventsComplete:   true,
		HasOlderMessages: start > 0,
		HasNewerMessages: end < total,
		PageMessageIDs:   pageIDs,
	}
	if start > 0 && len(pageMsgs) > 0 {
		history.NextBefore = &api.MessageCursor{Ordinal: int64(start + 1), ID: pageMsgs[0].ID}
	}
	detail.Messages = pageMsgs
	detail.History = history
	return detail
}

func pgHistoryBeforeIndex(messages []Message, before *api.MessageCursor) int {
	for i, msg := range messages {
		if msg.ID == before.ID {
			return i
		}
	}
	if before.Ordinal > 0 && int(before.Ordinal-1) < len(messages) {
		return int(before.Ordinal - 1)
	}
	return len(messages)
}

func (a *Application) isPGAuthorityActive() bool {
	if a == nil || a.turns == nil {
		return false
	}
	local, ok := a.turns.repository.(*LocalConversationRepository)
	return ok && local.usePGAuthority()
}

func callPGProjectOperation(request api.Request) (json.RawMessage, error) {
	switch request.Operation {
	case "project.list", "project.thread.list", "project.memory.list":
		return json.RawMessage(`[]`), nil
	case "project.memory.page":
		return json.RawMessage(`{"items":[],"hasMore":false}`), nil
	default:
		return nil, ErrCapabilityUnavailable
	}
}

func (r *LocalConversationRepository) ImportConversation(ctx context.Context, c Conversation, messages []Message) (Conversation, error) {
	switch {
	case hostedInControlPlane(c.Type):
		return r.PostgresRepository.ImportConversation(ctx, c, messages)
	case r.usePGAuthority():
		return r.importPGConversation(ctx, c, messages)
	default:
		return r.importRunnerConversation(ctx, c, messages)
	}
}

func (r *LocalConversationRepository) importRunnerConversation(ctx context.Context, c Conversation, messages []Message) (Conversation, error) {
	encoded, err := json.Marshal(struct {
		Conversation Conversation
		Messages     []Message
	}{Conversation: c, Messages: messages})
	if err != nil {
		return Conversation{}, err
	}
	var imported Conversation
	if err = r.call(ctx, c.UserID, api.Request{Operation: "context.import", WorkspaceID: c.WorkspaceID, Value: encoded}, &imported); err != nil {
		return Conversation{}, err
	}
	return imported, nil
}

func (r *LocalConversationRepository) importPGConversation(ctx context.Context, c Conversation, messages []Message) (Conversation, error) {
	if existing, lookupErr := r.getPGConversationBinding(ctx, c.UserID, c.ID); lookupErr == nil {
		if existing.WorkspaceID != c.WorkspaceID {
			return Conversation{}, ErrConflict
		}
		return existing, nil
	} else if !errors.Is(lookupErr, ErrNotFound) {
		return Conversation{}, lookupErr
	}
	now := utcTimeOrNow(c.UpdatedAt)
	c.RunningTurnCount, c.LastTurnStatus, c.ExecutionState = 0, "", ""
	if err := upsertPGConversation(ctx, r.pgAuthority, c, false); err != nil {
		return Conversation{}, err
	}
	for _, msg := range messages {
		msg.ConversationID = c.ID
		if _, err := r.appendPGMessage(ctx, c, msg, now); err != nil {
			return Conversation{}, err
		}
	}
	return c, nil
}
