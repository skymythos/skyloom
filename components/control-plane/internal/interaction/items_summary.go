package interaction

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type taskSummarySource interface {
	ItemSource
	TaskSummaryRevision(context.Context, Scope) (string, error)
	VisibleTaskSummaries(context.Context, Scope, []Item) ([]Item, error)
}

func (s *ItemService) listTaskSummary(ctx context.Context, scope Scope, options ListOptions) (ItemPage, bool, error) {
	store, source, enabled := s.taskSummaryBackend()
	if !enabled {
		return ItemPage{}, false, nil
	}
	before, err := store.summaryVersion(ctx, scope, source)
	if err != nil {
		return ItemPage{}, false, err
	}
	page, err := store.taskSummaryPage(ctx, scope, source, options, before)
	if err != nil || before == "" {
		return page, true, err
	}
	after, err := store.summaryVersion(ctx, scope, source)
	if err != nil {
		return ItemPage{}, false, err
	}
	if before == after {
		page.SnapshotVersion = after
	} else {
		page.WindowDigests = nil
	}
	return page, true, nil
}

func (s *ItemService) taskSummaryBackend() (*PostgresItemStore, taskSummarySource, bool) {
	store, postgres := s.store.(*PostgresItemStore)
	source, supported := s.sources["task_completion_approval"].(taskSummarySource)
	return store, source, postgres && supported && len(s.sources) == 1
}

func visibleSummaryPage(ctx context.Context, scope Scope, source taskSummarySource, items []Item, next string) (ItemPage, error) {
	visible, err := source.VisibleTaskSummaries(ctx, scope, items)
	if err != nil {
		return ItemPage{}, err
	}
	page := ItemPage{Items: []Item{}, NextCursor: next, Coverage: "partial", AsOf: time.Now().UTC()}
	for _, item := range visible {
		item.Actions = []Action{}
		item.Freshness = "stale"
		item.ViewRevision += ":stale"
		page.Items = append(page.Items, item)
	}
	page.KnownCount = len(page.Items)
	return page, nil
}

func (s *PostgresItemStore) summaryVersion(ctx context.Context, scope Scope, source taskSummarySource) (string, error) {
	taskVersion, err := source.TaskSummaryRevision(ctx, scope)
	if err != nil || taskVersion == "" {
		return "", err
	}
	itemsVersion, err := s.itemViewVersion(ctx, scope.WorkspaceID)
	if err != nil || itemsVersion == "" {
		return "", err
	}
	hash := sha256.Sum256([]byte("task-approval-summary-v2\x00" + taskVersion + "\x00" + itemsVersion))
	return hex.EncodeToString(hash[:]), nil
}

func (s *PostgresItemStore) itemViewVersion(ctx context.Context, workspace string) (string, error) {
	var version string
	err := s.pool.QueryRow(ctx, `SELECT t.oid::text || ':' || t.xmin::text || ':' || coalesce(v.version::text,'0')
 FROM pg_trigger t LEFT JOIN interaction_item_view_versions v ON v.workspace_id=$1
 WHERE t.tgrelid='interaction_items'::regclass AND t.tgname='interaction_item_view_changed'
 AND t.tgfoid=to_regprocedure('interaction_item_view_changed()')
 AND t.tgenabled IN ('O','A') AND t.tgtype=29 AND NOT t.tgisinternal`, workspace).Scan(&version)
	var dbErr *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &dbErr) && dbErr.Code == "42P01" {
		return "", nil
	}
	return version, err
}
