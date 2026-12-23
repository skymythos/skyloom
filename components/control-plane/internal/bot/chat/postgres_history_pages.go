package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

const hostedHistoryPageBytes = 4 << 20

// GetConversationPage 在同一PG快照读取有界已交付消息、完整当前交互及历史补页水位。
// 普通页不改变旧GetConversation的完整读取合同；额外执行源消息不进入历史页游标。
func (r *PostgresRepository) GetConversationPage(ctx context.Context, user, workspace, id string, query api.HistoryQuery) (ConversationDetail, error) {
	if !r.validPGHistoryScope(user, workspace, id) || !validHistoryQuery(query) {
		return ConversationDetail{}, ErrInvalid
	}
	if query.Limit == 0 {
		query.Limit = 50
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ConversationDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	conversation, err := readPGHistoryConversation(ctx, tx, user, workspace, id)
	if err != nil {
		return ConversationDetail{}, err
	}
	detail, err := readPGHistoryPage(ctx, tx, conversation, query)
	if err != nil {
		return ConversationDetail{}, err
	}
	return detail, tx.Commit(ctx)
}

func (r *PostgresRepository) validPGHistoryScope(user, workspace, id string) bool {
	return r != nil && r.pool != nil && user != "" && workspace != "" && id != ""
}

func readPGHistoryConversation(ctx context.Context, tx pgx.Tx, user, workspace, id string) (Conversation, error) {
	return scanConversation(tx.QueryRow(ctx, `SELECT `+conversationColumns+` FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL`, id, user, workspace))
}

func readPGHistoryPage(ctx context.Context, tx pgx.Tx, conversation Conversation, query api.HistoryQuery) (ConversationDetail, error) {
	if err := resolvePGHistoryLocation(ctx, tx, conversation.ID, &query); err != nil {
		return ConversationDetail{}, err
	}
	page, more, err := readPGHistoryMessages(ctx, tx, conversation.ID, query)
	if err != nil {
		return ConversationDetail{}, err
	}
	detail, page, more, err := hydratePGHistoryBudget(ctx, tx, conversation, page, more, query.MessageID)
	if err != nil {
		return detail, err
	}
	if detail.History, err = describePGHistoryPage(ctx, tx, conversation.ID, query, page, more); err != nil {
		return detail, err
	}
	if detail.HistoryObservations, err = readPGHistoryObservations(ctx, tx, conversation); err != nil {
		return detail, err
	}
	if detail.Conversation.StickyRecipient, err = loadConversationStickyRecipient(ctx, tx, conversation.ID); err != nil {
		return detail, err
	}
	return detail, nil
}

func hydratePGHistoryBudget(ctx context.Context, tx pgx.Tx, conversation Conversation, page []pgHistoryMessage, more bool, located string) (ConversationDetail, []pgHistoryMessage, bool, error) {
	detail := ConversationDetail{Conversation: conversation, Events: []Event{}, Proposals: []ActionProposal{}}
	if err := hydratePGHistoryState(ctx, tx, &detail, page, located); err != nil {
		return detail, page, more, err
	}
	trimmed, err := budgetPGHistoryMessages(page, detail.Messages)
	if err != nil {
		return detail, page, more, err
	}
	if len(trimmed) < len(page) {
		more, page = true, trimmed
		detail = ConversationDetail{Conversation: conversation, Events: []Event{}, Proposals: []ActionProposal{}}
		err = hydratePGHistoryState(ctx, tx, &detail, page, located)
	}
	return detail, page, more, err
}

func budgetPGHistoryMessages(page []pgHistoryMessage, messages []Message) ([]pgHistoryMessage, error) {
	byID := make(map[string]Message, len(messages))
	for _, message := range messages {
		byID[message.ID] = message
	}
	size, start := 0, len(page)
	for index, item := range slices.Backward(page) {
		bytes, err := pgHistoryMessageBytes(byID[item.message.ID])
		if err != nil {
			return nil, err
		}
		if start < len(page) && size+bytes > hostedHistoryPageBytes {
			break
		}
		size, start = size+bytes, index
	}
	return page[start:], nil
}

func pgHistorySnapshotCursor(ctx context.Context, tx pgx.Tx, conv string) (uint64, error) {
	var cursor uint64
	err := tx.QueryRow(ctx, hostedHistoryCursorSQL, conv).Scan(&cursor)
	return cursor, err
}

const hostedHistoryCursorSQL = `SELECT COALESCE(MAX(last.event_id),0) FROM workspace_agent_turns t LEFT JOIN LATERAL
 (SELECT event_id FROM workspace_agent_events WHERE turn_id=t.id ORDER BY event_id DESC LIMIT 1) last ON true WHERE t.conversation_id=$1`

func describePGHistoryPage(ctx context.Context, tx pgx.Tx, conv string, query api.HistoryQuery, page []pgHistoryMessage, more bool) (*api.HistoryMetadata, error) {
	history := &api.HistoryMetadata{Version: 1, HasOlderMessages: more, PageMessageIDs: []string{}}
	var err error
	if history.SnapshotCursor, err = pgHistorySnapshotCursor(ctx, tx, conv); err != nil {
		return nil, err
	}
	history.EventsComplete = history.SnapshotCursor == 0
	if !history.EventsComplete {
		zero := uint64(0)
		history.NextEventCursor = &zero
	}
	for _, item := range page {
		history.PageMessageIDs = append(history.PageMessageIDs, item.message.ID)
	}
	if len(page) == 0 {
		if query.Before == nil && query.MessageID == "" {
			return history, nil
		}
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_chat_messages WHERE conversation_id=$1 AND delivered_at IS NOT NULL)`, conv).Scan(&history.HasNewerMessages)
		return history, err
	}
	if more {
		cursor := page[0].cursor
		history.NextBefore = &cursor
	}
	last := page[len(page)-1]
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_chat_messages WHERE conversation_id=$1 AND delivered_at IS NOT NULL AND (delivered_at,id)>($2,$3))`, conv, last.at, last.message.ID).Scan(&history.HasNewerMessages)
	return history, err
}

func pgHistoryMessageBytes(message Message) (int, error) {
	raw, err := json.Marshal(message)
	return len(raw), err
}

func pgHistoryNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

const platformAssistantAssetID = "platform-assistant"

func cloneMessageAgent(agent *MessageAgent) *MessageAgent {
	if agent == nil {
		return nil
	}
	copied := *agent
	return &copied
}

func isStickyEmployeeRecipient(agent *MessageAgent) bool {
	if agent == nil || strings.TrimSpace(agent.SessionID) == "" {
		return false
	}
	return strings.TrimSpace(agent.AgentAssetID) != platformAssistantAssetID
}

// deriveConversationStickyRecipient derives the active direct-employee target
// from the latest user message in chronological order. If the latest user
// message has no employee recipient (sent back to SkyBot), it returns nil.
func deriveConversationStickyRecipient(messages []Message) *MessageAgent {
	for _, message := range slices.Backward(messages) {
		if message.Role != "user" {
			continue
		}
		if isStickyEmployeeRecipient(message.Recipient) {
			return cloneMessageAgent(message.Recipient)
		}
		return nil
	}
	return nil
}

func loadConversationStickyRecipient(ctx context.Context, query pgx.Tx, conversationID string) (*MessageAgent, error) {
	var raw []byte
	err := query.QueryRow(ctx, `SELECT recipient FROM workspace_chat_messages WHERE conversation_id=$1 AND role='user' ORDER BY delivered_at DESC, id DESC LIMIT 1`, conversationID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) || len(raw) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid(raw) {
		return nil, nil
	}
	var agent MessageAgent
	_ = json.Unmarshal(raw, &agent)
	if !isStickyEmployeeRecipient(&agent) {
		return nil, nil
	}
	return &agent, nil
}
