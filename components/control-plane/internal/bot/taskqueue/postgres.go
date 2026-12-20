package taskqueue

import (
	"context"
	"errors"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store 从既有权威表读取队列，不创建影子 Task，不持久化另一套状态。
// 调用方须先验证 owner 为当前活跃用户且有工作区访问权；Task 沿用原有工作区访问范围。
type Store struct{ Pool *pgxpool.Pool }

func queueSQL() string {
	return queueSource(remotetask.QueueSourceSQL())
}

func queueSource(source string) string {
	return `WITH sources AS (` + source + `),
 filtered AS (SELECT * FROM sources WHERE ($2='' OR strpos(lower(title || ' ' || id),lower($2))>0)
 AND ($3='' OR status=$3)) `
}

// List 在一个只读快照中筛选、排序、分页和投影正式 Task。
// 例如 page=2,size=20 → 排序后的第 21–40 项及同范围 total；无记录返回空页。
// 不接受空 owner；读、解码或提交失败均返回错误，不把部分投影当作成功页。
func (s Store) List(ctx context.Context, owner string, q Query) (Page, error) {
	if strings.TrimSpace(owner) == "" || !q.Valid() {
		return Page{}, ErrInvalid
	}
	if s.Pool == nil {
		return Page{}, errors.New("task queue PostgreSQL pool is unavailable")
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Page{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	page, err := listPage(ctx, tx, owner, q)
	if err != nil {
		return Page{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Page{}, err
	}
	return page, nil
}

func listPage(ctx context.Context, tx pgx.Tx, owner string, q Query) (Page, error) {
	var err error
	var revision string
	if q.Summary {
		revision, err = inboxRevision(ctx, tx, owner, q.WorkspaceID)
		if err != nil {
			return Page{}, err
		}
		if q.Page == 1 && revision != "" && q.KnownRevision == revision {
			return Page{SnapshotVersion: revision, NotModified: true}, nil
		}
	}
	page, err := readPage(ctx, tx, q, owner)
	if err != nil {
		return Page{}, err
	}
	if q.Summary {
		page.SnapshotVersion = revision
		err = fillInboxPage(ctx, tx, q.WorkspaceID, owner, page.Items)
	} else {
		err = fillPage(ctx, tx, q.WorkspaceID, page.Items)
	}
	if err != nil {
		return Page{}, err
	}
	return page, nil
}

func inboxRevision(ctx context.Context, tx pgx.Tx, owner, workspace string) (string, error) {
	revision, err := notification.TaskViewRevision(ctx, tx, owner, workspace)
	if err != nil || revision == "" {
		return "", err
	}
	return "task-question-projection-v2-" + revision, nil
}

func readPage(ctx context.Context, tx pgx.Tx, q Query, owner string) (Page, error) {
	page := Page{Items: []Item{}}
	source := queueSQL()
	args := []any{q.WorkspaceID, q.Query, q.Status}
	if q.Summary {
		source = queueSource(remotetask.InboxQueueSourceSQL())
		args = append(args, owner)
	}
	if err := tx.QueryRow(ctx, source+`SELECT count(*) FROM filtered`, args...).Scan(&page.Total); err != nil {
		return Page{}, err
	}
	paging := ` LIMIT $4 OFFSET $5`
	if q.Summary {
		paging = ` LIMIT $5 OFFSET $6`
	}
	args = append(args, q.Size, (q.Page-1)*q.Size)
	rows, err := tx.Query(ctx, source+`SELECT source,id,title,status,created_at FROM filtered ORDER BY created_at DESC,source DESC,id DESC`+paging, args...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Item
		if err = rows.Scan(&item.Source, &item.ID, &item.Title, &item.Status, &item.CreatedAt); err != nil {
			return Page{}, err
		}
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

func pageTaskIDs(items []Item) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

func fillPage(ctx context.Context, tx pgx.Tx, workspace string, items []Item) error {
	tasks, err := remotetask.QueueSnapshots(ctx, tx, workspace, pageTaskIDs(items))
	if err != nil {
		return err
	}
	for i := range items {
		value, ok := tasks[items[i].ID]
		if !ok {
			return errors.New("task queue snapshot missing")
		}
		items[i].Task = &value
	}
	return nil
}

func fillInboxPage(ctx context.Context, tx pgx.Tx, workspace, owner string, items []Item) error {
	questions, err := remotetask.QueueInboxQuestions(ctx, tx, workspace, owner, pageTaskIDs(items))
	if err != nil {
		return err
	}
	for i, item := range items {
		values, ok := questions[item.ID]
		if !ok {
			return errors.New("task queue snapshot missing")
		}
		items[i].Task = &taskcontract.Snapshot{
			TaskID: item.ID, Title: item.Title, Status: taskcontract.TaskStatus(item.Status), WorkspaceID: workspace, Questions: values,
		}
	}
	return nil
}
