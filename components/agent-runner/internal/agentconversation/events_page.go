package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// EventHistory 返回固定快照及Turn集合的一页原始事件，无匹配页不会产生续页游标。
// 实时追加不改变ThroughCursor；取完本集合后由客户端从快照水位继续订阅。
func (s *Store) EventHistory(ctx context.Context, ws, conv string, query api.EventHistoryQuery) (api.EventHistoryPage, error) {
	if err := normalizeEventHistoryQuery(&query); err != nil {
		return api.EventHistoryPage{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.EventHistoryPage{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.conversation(ctx, tx, ws, conv); err != nil {
		return api.EventHistoryPage{}, err
	}
	var current uint64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(cursor),0) FROM events WHERE conversation=?`, conv).Scan(&current); err != nil {
		return api.EventHistoryPage{}, err
	}
	if query.ThroughCursor > current {
		return api.EventHistoryPage{}, ErrConflict
	}
	return readEventHistory(ctx, tx, conv, query)
}

func normalizeEventHistoryQuery(query *api.EventHistoryQuery) error {
	if query.Limit == 0 {
		query.Limit = 128
	}
	if query.Limit < 1 || query.Limit > 256 || query.AfterCursor > query.ThroughCursor {
		return ErrInvalid
	}
	return validateHistoryTurnFilter(query.TurnIDs)
}

func validateHistoryTurnFilter(ids []string) error {
	if ids == nil {
		return nil
	}
	if len(ids) == 0 || len(ids) > 200 {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !validID(id) || seen[id] {
			return ErrInvalid
		}
		seen[id] = true
	}
	return nil
}

func readEventHistory(ctx context.Context, tx *sql.Tx, conv string, query api.EventHistoryQuery) (api.EventHistoryPage, error) {
	page := api.EventHistoryPage{Events: []api.Event{}, ThroughCursor: query.ThroughCursor}
	condition := "conversation=? AND cursor>? AND cursor<=?"
	args := []any{conv, query.AfterCursor, query.ThroughCursor}
	if query.TurnIDs != nil {
		condition += " AND turn IN (SELECT value FROM json_each(?))"
		args = append(args, string(encode(query.TurnIDs)))
	}
	args = append(args, query.Limit+1)
	rows, err := tx.QueryContext(ctx, `SELECT cursor,document FROM events WHERE `+condition+` ORDER BY cursor LIMIT ?`, args...)
	if err != nil {
		return page, err
	}
	defer func() { _ = rows.Close() }()
	size := 0
	for rows.Next() {
		var raw []byte
		var event api.Event
		if err = rows.Scan(&event.Cursor, &raw); err != nil {
			return page, err
		}
		cursor := event.Cursor
		if json.Unmarshal(raw, &event) != nil {
			return page, ErrInvalid
		}
		event.Cursor = cursor
		bytes := len(encode(event))
		if len(page.Events) == query.Limit || len(page.Events) > 0 && size+bytes > historyPageBytes {
			page.HasMore = true
			next := page.Events[len(page.Events)-1].Cursor
			page.NextCursor = &next
			break
		}
		page.Events, size = append(page.Events, event), size+bytes
	}
	return page, rows.Err()
}
