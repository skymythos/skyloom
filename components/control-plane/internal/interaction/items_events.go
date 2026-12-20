package interaction

import (
	"context"
	"time"
)

// ItemEvent 是首次启用之后产生的新请求通知事实；与首次事项投影同事务保存。
type ItemEvent struct {
	SourceKey       string
	EventID         string
	WorkspaceID     string
	ItemID          string
	RecipientUserID string
	Revision        int64
	Title           string
	ObservedAt      time.Time
}

func (s *PostgresItemStore) PendingItemEvents(ctx context.Context, limit int) ([]ItemEvent, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	rows, err := s.pool.Query(ctx, `SELECT e.event_id,e.workspace_id,e.item_id,e.recipient_user_id,e.revision,i.payload->>'title',e.observed_at FROM interaction_item_events e JOIN interaction_items i USING(workspace_id,item_id) WHERE NOT e.delivered AND e.available_at<=now() ORDER BY e.available_at,e.observed_at,e.event_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []ItemEvent{}
	for rows.Next() {
		var event ItemEvent
		if err = rows.Scan(&event.EventID, &event.WorkspaceID, &event.ItemID, &event.RecipientUserID, &event.Revision, &event.Title, &event.ObservedAt); err != nil {
			return nil, err
		}
		event.SourceKey = event.ItemID
		events = append(events, event)
	}
	return events, rows.Err()
}
func (s *PostgresItemStore) CompleteItemEvent(ctx context.Context, eventID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE interaction_item_events SET delivered=true WHERE event_id=$1`, eventID)
	return err
}

// DeferItemEvent 释放失败事件的队首位置，持久退避上限五分钟。
func (s *PostgresItemStore) DeferItemEvent(ctx context.Context, eventID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE interaction_item_events SET attempts=attempts+1,available_at=now()+LEAST(300,power(2,LEAST(attempts+1,9))) * interval '1 second' WHERE event_id=$1 AND NOT delivered`, eventID)
	return err
}
