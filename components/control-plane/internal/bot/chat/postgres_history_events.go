package workspaceagent

import (
	"context"
	"encoding/json"
	"math"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

// GetConversationEventHistory 在固定上界内对所选Turn直接SQL分页，历史水位不推进实时流。
func (r *PostgresRepository) GetConversationEventHistory(ctx context.Context, user, workspace, id string, query api.EventHistoryQuery) (api.EventHistoryPage, error) {
	if !r.validPGHistoryScope(user, workspace, id) || !validEventHistoryQuery(query) {
		return api.EventHistoryPage{}, ErrInvalid
	}
	if query.Limit == 0 {
		query.Limit = 128
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return api.EventHistoryPage{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = readPGHistoryConversation(ctx, tx, user, workspace, id); err != nil {
		return api.EventHistoryPage{}, err
	}
	head, err := pgHistorySnapshotCursor(ctx, tx, id)
	if err != nil {
		return api.EventHistoryPage{}, err
	}
	if query.ThroughCursor > head {
		return api.EventHistoryPage{}, ErrConflict
	}
	page, err := readPGHistoryEventPage(ctx, tx, id, query)
	if err != nil {
		return page, err
	}
	return page, tx.Commit(ctx)
}

func readPGHistoryEventPage(ctx context.Context, tx pgx.Tx, conv string, query api.EventHistoryQuery) (api.EventHistoryPage, error) {
	page := api.EventHistoryPage{Events: []api.Event{}, ThroughCursor: query.ThroughCursor}
	after, through, err := pgHistorySignedCursors(query)
	if err != nil {
		return page, err
	}
	rows, err := tx.Query(ctx, `SELECT `+prefixed(eventColumns, "e")+` FROM workspace_agent_events e JOIN workspace_agent_turns t ON t.id=e.turn_id
 WHERE t.conversation_id=$1 AND e.event_id>$2 AND e.event_id<=$3 AND ($4::text[] IS NULL OR e.turn_id=ANY($4::text[])) ORDER BY e.event_id LIMIT $5`, conv, after, through, query.TurnIDs, query.Limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	size := 0
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return page, err
		}
		converted, bytes, err := pgHistoryEventItem(event)
		if err != nil {
			return page, err
		}
		if len(page.Events) == query.Limit || len(page.Events) > 0 && size+bytes > hostedHistoryPageBytes {
			last := page.Events[len(page.Events)-1].Cursor
			page.HasMore, page.NextCursor = true, &last
			break
		}
		page.Events, size = append(page.Events, converted), size+bytes
	}
	return page, rows.Err()
}

func pgHistorySignedCursors(query api.EventHistoryQuery) (int64, int64, error) {
	if query.AfterCursor > math.MaxInt64 || query.ThroughCursor > math.MaxInt64 {
		return 0, 0, ErrConflict
	}
	return int64(query.AfterCursor), int64(query.ThroughCursor), nil
}

func pgHistoryEventItem(event Event) (api.Event, int, error) {
	var converted api.Event
	if err := convertLocal(event, &converted); err != nil {
		return converted, 0, err
	}
	raw, err := json.Marshal(converted)
	return converted, len(raw), err
}

func readPGHistoryEvents(ctx context.Context, tx pgx.Tx, query string, args ...any) ([]Event, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}
