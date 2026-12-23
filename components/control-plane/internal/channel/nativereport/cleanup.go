package nativereport

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/jackc/pgx/v5"
)

// GroupWorkContentDeleter 按 root 删除群 Work 报告正文前缀；已不存在时返回 nil。
// 实现必须覆盖 org/work-reports/<rootID>/，不得沿用户或工作区扩张删除范围。
type GroupWorkContentDeleter interface {
	DeleteGroupWorkContent(context.Context, string) error
}

// GroupCleanupScope 包含已解散群的别名及报告正文所属 roots，含 SQL 创建失败的 journal。
type GroupCleanupScope struct {
	GroupIDs []string
	RootIDs  []string
}

// CollectGroupScope 先核实永久解散并 fence 全部别名，再收集可重试删除的精确 root 范围。
func (p Postgres) CollectGroupScope(ctx context.Context, groupID string) (GroupCleanupScope, error) {
	repo, err := collaborationrun.NewPostgresRepository(p.Pool)
	if err != nil {
		return GroupCleanupScope{}, err
	}
	work, err := repo.CollectGroupScope(ctx, groupID)
	if err != nil {
		return GroupCleanupScope{}, err
	}
	rows, err := p.Pool.Query(ctx, `SELECT r.root_id FROM fusion_work_reports r WHERE r.scope->>'GroupID'=ANY($1::text[])
 AND NOT EXISTS(SELECT 1 FROM collaboration_roots c WHERE c.id=r.root_id AND (c.audience_kind<>'group' OR c.audience_id<>ALL($1::text[])))
 UNION SELECT o.root_id FROM fusion_work_report_objects o WHERE o.group_id=ANY($1::text[])
 AND NOT EXISTS(SELECT 1 FROM collaboration_roots c WHERE c.id=o.root_id AND (c.audience_kind<>'group' OR c.audience_id<>ALL($1::text[])))`, work.GroupIDs)
	if err != nil {
		return GroupCleanupScope{}, err
	}
	defer rows.Close()
	roots := append([]string(nil), work.RootIDs...)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return GroupCleanupScope{}, err
		}
		roots = append(roots, id)
	}
	if err = rows.Err(); err != nil {
		return GroupCleanupScope{}, err
	}
	return GroupCleanupScope{GroupIDs: work.GroupIDs, RootIDs: uniqueCleanupRoots(roots)}, nil
}

func uniqueCleanupRoots(roots []string) []string {
	seen := make(map[string]bool, len(roots))
	result := make([]string, 0, len(roots))
	for _, root := range roots {
		if !seen[root] {
			result = append(result, root)
			seen[root] = true
		}
	}
	sort.Strings(result)
	return result
}

// DeleteGroupData 先删正文前缀，全部成功后才删除报告、投影和 journal。
// 对象或 SQL 删除失败均保留可重新收集的范围，重复执行安全；root SQL 由 collaborationrun 清理。
// 例如 r1 已删除、r2 对象失败 → 返回错误且 SQL/journal 保留；重试全部成功 → 删除本群投影。
func (p Postgres) DeleteGroupData(ctx context.Context, groupID string, bodies GroupWorkContentDeleter) error {
	if bodies == nil {
		return ErrInvalid
	}
	scope, err := p.CollectGroupScope(ctx, groupID)
	if err != nil {
		return err
	}
	return purgeGroupReports(ctx, scope, bodies, p.deleteGroupReportRows)
}

func purgeGroupReports(ctx context.Context, scope GroupCleanupScope, bodies GroupWorkContentDeleter, removeRows func(context.Context, GroupCleanupScope) error) error {
	for _, root := range scope.RootIDs {
		if !safeCleanupRoot(root) {
			return ErrInvalid
		}
		if err := bodies.DeleteGroupWorkContent(ctx, root); err != nil {
			return fmt.Errorf("delete group report content %s: %w", root, err)
		}
	}
	return removeRows(ctx, scope)
}

func safeCleanupRoot(root string) bool {
	return strings.TrimSpace(root) != "" && root != "." && root != ".." && !strings.ContainsAny(root, `/\`)
}

func (p Postgres) deleteGroupReportRows(ctx context.Context, scope GroupCleanupScope) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := []string{
		`DELETE FROM fusion_work_reports WHERE root_id=ANY($1::text[]) OR scope->>'GroupID'=ANY($2::text[])`,
		`DELETE FROM fusion_work_intakes WHERE root_id=ANY($1::text[]) OR scope->>'GroupID'=ANY($2::text[])`,
		`DELETE FROM fusion_work_presentations WHERE root_id=ANY($1::text[])`,
		`DELETE FROM fusion_work_material_inputs WHERE root_id=ANY($1::text[])`,
		`DELETE FROM fusion_work_material_versions WHERE root_id=ANY($1::text[])`,
		`DELETE FROM fusion_work_material_decisions WHERE root_id=ANY($1::text[])`,
		`DELETE FROM fusion_work_cards WHERE root_id=ANY($1::text[])`,
		`DELETE FROM fusion_work_report_objects WHERE root_id=ANY($1::text[]) OR group_id=ANY($2::text[])`,
	}
	for _, query := range queries {
		// pgx 只接收语句实际引用的参数数目。
		args := []any{scope.RootIDs}
		if strings.Contains(query, "$2") {
			args = append(args, scope.GroupIDs)
		}
		if _, err = tx.Exec(ctx, query, args...); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// WriteBody 在持久 journal 提交后，持同群行锁写正文；已确认解散的迟到 Put 被拒绝。
// 跨正文 I/O 持锁用于让解散确认等待已开始的 Put；Put 失败不会回滚已提交的清理范围。
// 例如 r/hash 在群有效时写入 → journal 保留直至清理；群已解散 → 拒绝且不调用 write。
func (p Postgres) WriteBody(ctx context.Context, scope Scope, key string, write func() error) error {
	prefix := "org/work-reports/" + scope.RootID + "/"
	if !safeCleanupRoot(scope.RootID) || !strings.HasPrefix(key, prefix) || !safeCleanupRoot(strings.TrimPrefix(key, prefix)) || write == nil {
		return ErrInvalid
	}
	if err := p.journalReportBody(ctx, scope, key); err != nil {
		return err
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockWork(ctx, tx, scope); err != nil {
		return err
	}
	return errors.Join(write(), tx.Commit(ctx))
}

func (p Postgres) journalReportBody(ctx context.Context, scope Scope, key string) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockWork(ctx, tx, scope); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_work_report_objects(root_id,group_id,object_key) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, scope.RootID, scope.GroupID, key)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func lockReportGroup(ctx context.Context, tx pgx.Tx, groupID string) error {
	_, err := tx.Exec(ctx, `SELECT fusion_require_live_work_group($1)`, groupID)
	return err
}
