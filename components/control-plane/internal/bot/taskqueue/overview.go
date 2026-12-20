package taskqueue

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// OverviewQuery 以创建时间定义逻辑工作队列的 cohort；重试代次不会增加业务任务数。
// 仅覆盖正式 Task，聊天 Work 和 Automation 不计入。
type OverviewQuery struct {
	Query
	ProjectID string
	From, To  time.Time
}

func (q OverviewQuery) Valid() bool {
	if !q.Query.Valid() {
		return false
	}
	return overviewWindowValid(q.From, q.To) && utf8.RuneCountInString(q.Query.Query) <= 200 && utf8.RuneCountInString(q.ProjectID) <= 200
}

func overviewWindowValid(from, to time.Time) bool {
	return !from.IsZero() && to.After(from) && to.Sub(from) <= 366*24*time.Hour
}

// Overview 保留未知验收/交付为 null；执行完成不构成人工验收或业务交付证据。
// Counts 与 Items 在同一授权、筛选和只读数据库快照中计算，非当前页局部统计。
type Overview struct {
	Items              []OverviewItem   `json:"items"`
	Buckets            []OverviewBucket `json:"buckets"`
	Counts             map[string]int   `json:"counts"`
	Total              int              `json:"total"`
	Succeeded          int              `json:"succeeded"`
	Failed             int              `json:"failed"`
	SuccessRate        *float64         `json:"successRate"`
	AcceptedDeliveries *int             `json:"acceptedDeliveries"`
	HumanIntervention  *int             `json:"humanIntervention"`
	AsOf               time.Time        `json:"asOf"`
	From               time.Time        `json:"from"`
	To                 time.Time        `json:"to"`
	Coverage           string           `json:"coverage"`
}

type OverviewBucket struct {
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Total     int       `json:"total"`
	Succeeded int       `json:"succeeded"`
	Failed    int       `json:"failed"`
}

type OverviewItem struct {
	Item
	ProjectID string `json:"projectId"`
}

// overviewSQL 保留原 Task 的工作区权限；内部 serverless 调用不作为业务任务重复计数。
func overviewSQL() string {
	return queueSQL() + `, dimensions AS (SELECT f.*,
 coalesce(t.payload->'request'->>'projectId','') AS project_id
 FROM filtered f JOIN task_orchestration_records t ON t.task_id=f.id AND t.workspace_id=$1
 WHERE coalesce(t.payload->'request'->>'runtimeClass','') <> 'serverless'),
 cohort AS (SELECT * FROM dimensions WHERE created_at >= $4 AND created_at < $5
 AND ($6='' OR project_id=$6)) `
}

func overviewArgs(q OverviewQuery) []any {
	return []any{q.WorkspaceID, q.Query.Query, q.Status, q.From, q.To, q.ProjectID}
}

// ReadOverview 返回完整 cohort 指标及全局分页；依赖失败返回错误，不伪装为零任务。
func (s Store) ReadOverview(ctx context.Context, owner string, q OverviewQuery) (Overview, error) {
	if strings.TrimSpace(owner) == "" || !q.Valid() || s.Pool == nil {
		return Overview{}, ErrInvalid
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Overview{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	result := Overview{Items: []OverviewItem{}, Counts: map[string]int{}, From: q.From, To: q.To, Coverage: "task_only"}
	if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&result.AsOf); err != nil {
		return Overview{}, err
	}
	if err = readOverviewCounts(ctx, tx, q, &result); err != nil {
		return Overview{}, err
	}
	if err = readOverviewBuckets(ctx, tx, q, &result); err != nil {
		return Overview{}, err
	}
	if err = readOverviewItems(ctx, tx, q, &result); err != nil {
		return Overview{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Overview{}, err
	}
	return result, nil
}

func readOverviewCounts(ctx context.Context, tx pgx.Tx, q OverviewQuery, result *Overview) error {
	rows, err := tx.Query(ctx, overviewSQL()+"SELECT status,count(*) FROM cohort GROUP BY status", overviewArgs(q)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int
		if err = rows.Scan(&status, &count); err != nil {
			return err
		}
		result.Counts[status] = count
		result.Total += count
	}
	if err = rows.Err(); err != nil {
		return err
	}
	result.Succeeded, result.Failed = result.Counts["completed"], result.Counts["failed"]
	if denominator := result.Succeeded + result.Failed; denominator > 0 {
		rate := float64(result.Succeeded) / float64(denominator)
		result.SuccessRate = &rate
	}
	return nil
}

func readOverviewItems(ctx context.Context, tx pgx.Tx, q OverviewQuery, result *Overview) error {
	args := append(overviewArgs(q), q.Size, (q.Page-1)*q.Size)
	rows, err := tx.Query(ctx, overviewSQL()+"SELECT source,id,title,status,created_at,project_id FROM cohort ORDER BY created_at DESC,source DESC,id DESC LIMIT $7 OFFSET $8", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item OverviewItem
		if err = rows.Scan(&item.Source, &item.ID, &item.Title, &item.Status, &item.CreatedAt, &item.ProjectID); err != nil {
			return err
		}
		result.Items = append(result.Items, item)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	items := make([]Item, len(result.Items))
	for i := range result.Items {
		items[i] = result.Items[i].Item
	}
	if err = fillPage(ctx, tx, q.WorkspaceID, items); err != nil {
		return err
	}
	for i := range items {
		result.Items[i].Item = items[i]
	}
	return nil
}

func makeOverviewBuckets(from, to time.Time) []OverviewBucket {
	buckets := []OverviewBucket{}
	for start := from; start.Before(to); {
		end := start.Add(24 * time.Hour)
		if end.After(to) {
			end = to
		}
		buckets = append(buckets, OverviewBucket{From: start, To: end})
		start = end
	}
	return buckets
}

func readOverviewBuckets(ctx context.Context, tx pgx.Tx, q OverviewQuery, result *Overview) error {
	result.Buckets = makeOverviewBuckets(q.From, q.To)
	rows, err := tx.Query(ctx, overviewSQL()+"SELECT floor(extract(epoch from (created_at - $4::timestamptz))/86400)::int, status, count(*) FROM cohort GROUP BY 1, status", overviewArgs(q)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var index, count int
		var status string
		if err := rows.Scan(&index, &status, &count); err != nil {
			return err
		}
		if index < 0 || index >= len(result.Buckets) {
			return ErrInvalid
		}
		addOverviewBucket(&result.Buckets[index], status, count)
	}
	return rows.Err()
}
func addOverviewBucket(bucket *OverviewBucket, status string, count int) {
	bucket.Total += count
	switch status {
	case "completed":
		bucket.Succeeded += count
	case "failed":
		bucket.Failed += count
	}
}
