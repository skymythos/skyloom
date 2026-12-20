package interaction

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/002_items.sql
var itemsMigration string

//go:embed migrations/004_item_views.sql
var itemViewsMigration string

type PostgresItemStore struct{ pool *pgxpool.Pool }

func NewPostgresItemStore(pool *pgxpool.Pool) (*PostgresItemStore, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresItemStore{pool}, nil
}
func (s *PostgresItemStore) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, itemsMigration+"\n"+itemViewsMigration)
	return err
}
func (s *PostgresItemStore) UpsertItem(ctx context.Context, item Item) error {
	if !validText(item.ItemID, 200) || !validText(item.WorkspaceID, 200) || !validText(item.SourceKind, 100) || item.ObservedAt.IsZero() {
		return ErrInvalid
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	// 旧观测不能覆盖新投影；已解决请求不因迟到 pending 再次打开。
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	changed, err := tx.Exec(ctx, `INSERT INTO interaction_items(item_id,workspace_id,source_kind,resource_id,state,observed_at,payload) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(workspace_id,item_id) DO UPDATE SET state=EXCLUDED.state,observed_at=EXCLUDED.observed_at,payload=EXCLUDED.payload
 WHERE interaction_items.observed_at<=EXCLUDED.observed_at AND (interaction_items.state='pending' OR EXCLUDED.state<>'pending')`, item.ItemID, item.WorkspaceID, item.SourceKind, item.SourceRef.ResourceID, item.State, item.ObservedAt, raw)
	if err != nil {
		return err
	}
	// 被版本/终态条件拒绝的观察不能单独制造通知事件。
	if changed.RowsAffected() == 0 {
		return tx.Commit(ctx)
	}
	if item.State == "pending" && item.RecipientUserID != "" {
		_, err = tx.Exec(ctx, `INSERT INTO interaction_item_events(event_id,workspace_id,item_id,recipient_user_id,revision,observed_at)
 SELECT $1,$2,$3,$4,1,$5 FROM interaction_activation WHERE source_kind=$6 AND activated_at<=$7
 ON CONFLICT DO NOTHING`, item.ItemID+":1", item.WorkspaceID, item.ItemID, item.RecipientUserID, item.ObservedAt, item.SourceKind, item.RequestedAt)
		if err != nil {
			return err
		}
	}
	if item.State != "pending" {
		if err = appendResolvedItemEvents(ctx, tx, item.WorkspaceID, item.ItemID, item.ObservedAt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func appendResolvedItemEvents(ctx context.Context, tx pgx.Tx, workspaceID, itemID string, observedAt time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO interaction_item_events(event_id,workspace_id,item_id,recipient_user_id,revision,observed_at)
 SELECT $1,e.workspace_id,e.item_id,e.recipient_user_id,2,$2 FROM interaction_item_events e JOIN interaction_items i USING(workspace_id,item_id)
 WHERE e.workspace_id=$3 AND e.item_id=$4 AND e.revision=1 AND i.state<>'pending' ON CONFLICT DO NOTHING`, itemID+":2", observedAt, workspaceID, itemID)
	return err
}

// InvalidateResource 将已删除/失联来源资源下仍处于 pending 的验收项置为 invalidated，并补发 revision=2 通知事件。
func (s *PostgresItemStore) InvalidateResource(ctx context.Context, workspaceID, sourceKind, resourceID string, observedAt time.Time) error {
	if !validText(workspaceID, 200) || !validText(sourceKind, 100) || !validText(resourceID, 200) || observedAt.IsZero() {
		return ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `UPDATE interaction_items
 SET state='invalidated',observed_at=$4,payload=jsonb_set(jsonb_set(payload,'{state}','"invalidated"'::jsonb),'{actions}','[]'::jsonb)
 WHERE workspace_id=$1 AND source_kind=$2 AND resource_id=$3 AND state='pending' AND observed_at<=$4
 RETURNING item_id`, workspaceID, sourceKind, resourceID, observedAt)
	if err != nil {
		return err
	}
	ids, err := scanItemIDs(rows)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = appendResolvedItemEvents(ctx, tx, workspaceID, id, observedAt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func scanItemIDs(rows pgx.Rows) ([]string, error) {
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (s *PostgresItemStore) GetStoredItem(ctx context.Context, workspaceID, id string) (Item, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT payload FROM interaction_items WHERE workspace_id=$1 AND item_id=$2`, workspaceID, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	if err != nil {
		return Item{}, err
	}
	var item Item
	err = json.Unmarshal(raw, &item)
	return item, err
}

type itemCursor struct {
	WorkspaceID string
	TaskID      string
	After       string
}

func encodeItemCursor(workspace, task, after string) string {
	raw, _ := json.Marshal(itemCursor{workspace, task, after})
	return base64.RawURLEncoding.EncodeToString(raw)
}
func decodeItemCursor(workspace string, options ListOptions) (string, error) {
	if options.Cursor == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(options.Cursor)
	if err != nil {
		return "", ErrInvalid
	}
	var cursor itemCursor
	if json.Unmarshal(raw, &cursor) != nil || cursor.WorkspaceID != workspace || cursor.TaskID != options.TaskID || !validText(cursor.After, 200) {
		return "", ErrInvalid
	}
	return cursor.After, nil
}
func (s *PostgresItemStore) ListStoredItems(ctx context.Context, workspace string, options ListOptions) ([]Item, string, error) {
	if options.Limit < 1 || options.Limit > 100 {
		return nil, "", ErrInvalid
	}
	return s.readStoredRange(ctx, workspace, options)
}

func (s *PostgresItemStore) readStoredRange(ctx context.Context, workspace string, options ListOptions) ([]Item, string, error) {
	after, err := decodeItemCursor(workspace, options)
	if err != nil {
		return nil, "", err
	}
	rows, err := s.pool.Query(ctx, `SELECT payload FROM interaction_items WHERE workspace_id=$1 AND state='pending' AND item_id>$2 AND ($3='' OR resource_id=$3) ORDER BY item_id LIMIT $4`, workspace, after, options.TaskID, options.Limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, "", err
		}
		var item Item
		if err = json.Unmarshal(raw, &item); err != nil {
			return nil, "", err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(items) > options.Limit {
		items = items[:options.Limit]
		next = encodeItemCursor(workspace, options.TaskID, items[len(items)-1].ItemID)
	}
	return items, next, nil
}
