package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const historyPageBytes = 4 << 20

type historyMessage struct {
	message api.Message
	cursor  api.MessageCursor
}

// DetailPage 在单一快照内返回有界消息、完整活跃执行状态及可续接水位。
// 历史事件必须显式分页获取；旧Detail的完整历史语义保持不变。
func (s *Store) DetailPage(ctx context.Context, ws, id string, query api.HistoryQuery) (api.Detail, error) {
	if err := normalizeHistoryQuery(&query); err != nil {
		return api.Detail{}, err
	}
	if err := s.prepareHistoryQuestions(ctx, ws, id); err != nil {
		return api.Detail{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Detail{}, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := s.conversation(ctx, tx, ws, id)
	if err != nil {
		return api.Detail{}, err
	}
	if err = resolveHistoryTurn(ctx, tx, id, &query); err != nil {
		return api.Detail{}, err
	}
	out, err := s.historyDetailSnapshot(ctx, tx, c, query)
	if err != nil {
		return api.Detail{}, err
	}
	return out, tx.Commit()
}

func (s *Store) historyDetailSnapshot(ctx context.Context, tx *sql.Tx, c api.Conversation, query api.HistoryQuery) (api.Detail, error) {
	page, more, err := readHistoryMessages(ctx, tx, c.ID, query)
	if err != nil {
		return api.Detail{}, err
	}
	out := api.Detail{Conversation: c, Events: []api.Event{}}
	if out.History, err = historyPageMetadata(ctx, tx, c.ID, query, page, more); err != nil {
		return out, err
	}
	out.History.SourceEpoch = s.sourceEpoch
	if out.Queue, err = readQueueState(ctx, tx, c.ID); err != nil {
		return out, err
	}
	if err = s.hydrateHistoryPage(ctx, tx, &out, page, query.Before == nil && query.MessageID == ""); err != nil {
		return out, err
	}
	if err = s.projectMessageThreadReferences(ctx, tx, &out); err != nil {
		return out, err
	}
	if out.HistoryObservations, err = readHistoryObservations(ctx, tx, c); err != nil {
		return out, err
	}
	return out, nil
}

func historyPageMetadata(ctx context.Context, tx *sql.Tx, conv string, query api.HistoryQuery, page []historyMessage, more bool) (*api.HistoryMetadata, error) {
	history := &api.HistoryMetadata{Version: 1, HasOlderMessages: more}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(cursor),0) FROM events WHERE conversation=?`, conv).Scan(&history.SnapshotCursor); err != nil {
		return nil, err
	}
	history.EventsComplete = history.SnapshotCursor == 0
	if !history.EventsComplete {
		cursor := uint64(0)
		history.NextEventCursor = &cursor
	}
	if more && len(page) > 0 {
		cursor := page[0].cursor
		history.NextBefore = &cursor
	}
	return history, describeHistoryWindow(ctx, tx, conv, query, page, history)
}

func describeHistoryWindow(ctx context.Context, tx *sql.Tx, conv string, query api.HistoryQuery, page []historyMessage, history *api.HistoryMetadata) error {
	history.PageMessageIDs = make([]string, 0, len(page))
	for _, item := range page {
		history.PageMessageIDs = append(history.PageMessageIDs, item.message.ID)
	}
	if query.Before == nil && query.MessageID == "" {
		return nil
	}
	if len(page) == 0 {
		return tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM messages WHERE conversation=?)`, conv).Scan(&history.HasNewerMessages)
	}
	newest := page[len(page)-1].cursor
	return tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM messages WHERE conversation=? AND (ordinal,id)>(?,?))`, conv, newest.Ordinal, newest.ID).Scan(&history.HasNewerMessages)
}

func normalizeHistoryQuery(query *api.HistoryQuery) error {
	if query.Limit == 0 {
		query.Limit = 50
	}
	if query.Limit < 1 || query.Limit > 200 || !validHistoryLocation(*query) {
		return ErrInvalid
	}
	if query.Before != nil {
		return validateHistoryMessageCursor(*query.Before)
	}
	if query.MessageID != "" && !validID(query.MessageID) {
		return ErrInvalid
	}
	return nil
}

func validHistoryLocation(query api.HistoryQuery) bool {
	locations := 0
	if query.Before != nil {
		locations++
	}
	for _, id := range []string{query.MessageID, query.TurnID} {
		if id != "" {
			if !validID(id) {
				return false
			}
			locations++
		}
	}
	return locations <= 1
}

func resolveHistoryTurn(ctx context.Context, tx *sql.Tx, conv string, query *api.HistoryQuery) error {
	if query.TurnID == "" {
		return nil
	}
	err := tx.QueryRowContext(ctx, `SELECT json_extract(document,'$.messageId') FROM turns WHERE conversation=? AND id=?`, conv, query.TurnID).Scan(&query.MessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func validateHistoryMessageCursor(cursor api.MessageCursor) error {
	if !validID(cursor.ID) || cursor.Ordinal < 0 {
		return ErrInvalid
	}
	return nil
}

func readHistoryMessages(ctx context.Context, tx *sql.Tx, conv string, query api.HistoryQuery) ([]historyMessage, bool, error) {
	condition, args, err := historyMessageFilter(ctx, tx, conv, query)
	if err != nil {
		return nil, false, err
	}
	args = append(args, query.Limit+1)
	// #nosec G202 -- condition仅由historyMessageFilter中的固定SQL片段构成；所有会话、身份与分页值均绑定参数。
	rows, err := tx.QueryContext(ctx, `SELECT id,ordinal,document FROM messages WHERE `+condition+` ORDER BY ordinal DESC,id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	result, size, more := []historyMessage{}, 0, false
	for rows.Next() {
		item, err := scanHistoryMessage(rows)
		if err != nil {
			return nil, false, err
		}
		bytes := len(encode(item.message))
		if len(result) == query.Limit || len(result) > 0 && size+bytes > historyPageBytes {
			more = true
			break
		}
		result, size = append(result, item), size+bytes
	}
	slices.Reverse(result)
	return result, more, rows.Err()
}

func historyMessageFilter(ctx context.Context, tx *sql.Tx, conv string, query api.HistoryQuery) (string, []any, error) {
	condition, args := "conversation=?", []any{conv}
	if query.MessageID != "" {
		var cursor api.MessageCursor
		cursor.ID = query.MessageID
		if err := tx.QueryRowContext(ctx, `SELECT ordinal FROM messages WHERE conversation=? AND id=?`, conv, cursor.ID).Scan(&cursor.Ordinal); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", nil, ErrNotFound
			}
			return "", nil, err
		}
		condition += " AND (ordinal,id)<=(?,?)"
		args = append(args, cursor.Ordinal, cursor.ID)
	} else if query.Before != nil {
		condition += " AND (ordinal,id)<(?,?)"
		args = append(args, query.Before.Ordinal, query.Before.ID)
	}
	return condition, args, nil
}

func scanHistoryMessage(row *sql.Rows) (historyMessage, error) {
	var item historyMessage
	var raw []byte
	if err := row.Scan(&item.cursor.ID, &item.cursor.Ordinal, &raw); err != nil {
		return item, err
	}
	if json.Unmarshal(raw, &item.message) != nil || item.message.ID != item.cursor.ID {
		return item, ErrInvalid
	}
	item.message.Ordinal = item.cursor.Ordinal
	return item, nil
}

func (s *Store) StateDetail(ctx context.Context, ws, id string) (api.Detail, error) {
	questions, err := s.ListQuestions(ctx, ws, id)
	if err != nil {
		return api.Detail{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Detail{}, err
	}
	defer func() { _ = tx.Rollback() }()
	out := api.Detail{Messages: []api.Message{}, Turns: []api.Turn{}, Events: []api.Event{}, Proposals: []json.RawMessage{}, Questions: questions}
	if err = s.loadStateDetailTx(ctx, tx, ws, id, &out); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) loadStateDetailTx(ctx context.Context, tx *sql.Tx, ws, id string, out *api.Detail) error {
	var err error
	if out.Conversation, err = s.conversation(ctx, tx, ws, id); err != nil {
		return err
	}
	if out.Queue, err = readQueueState(ctx, tx, id); err != nil {
		return err
	}
	if out.Messages, err = readConversationMessages(ctx, tx, id); err != nil {
		return err
	}
	if err = readStateTurnsAndProposals(ctx, tx, id, out); err != nil {
		return err
	}
	return s.projectStateDetailTx(ctx, tx, out)
}

func readStateTurnsAndProposals(ctx context.Context, tx *sql.Tx, id string, out *api.Detail) error {
	if err := readHistoryDocuments(ctx, tx, `SELECT document FROM turns WHERE conversation=? ORDER BY ordinal,id`, []any{id}, &out.Turns); err != nil {
		return err
	}
	if out.Turns == nil {
		out.Turns = []api.Turn{}
	}
	if err := readHistoryDocuments(ctx, tx, `SELECT document FROM collaboration WHERE conversation=? AND kind='proposal' ORDER BY id`, []any{id}, &out.Proposals); err != nil {
		return err
	}
	if out.Proposals == nil {
		out.Proposals = []json.RawMessage{}
	}
	return nil
}

func (s *Store) projectStateDetailTx(ctx context.Context, tx *sql.Tx, out *api.Detail) error {
	if err := applyLoadedDetailStatus(ctx, tx, out); err != nil {
		return err
	}
	if err := projectLegacyMessageContent(out); err != nil {
		return err
	}
	if err := projectLegacyLiveMessages(ctx, tx, out); err != nil {
		return err
	}
	return s.projectMessageThreadReferences(ctx, tx, out)
}

func stripStateTurnFiles(detail api.Detail, err error) (api.Detail, error) {
	if err != nil {
		return detail, err
	}
	for i := range detail.Turns {
		if detail.Turns[i].Instructions == nil {
			continue
		}
		for j := range detail.Turns[i].Instructions.Sources {
			detail.Turns[i].Instructions.Sources[j].Files = nil
		}
	}
	return detail, nil
}
