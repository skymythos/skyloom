package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

type legacyRepositoryClone struct {
	repositoryCloneRecord
	MigratedAt    *time.Time
	MigratedState string
}

// ensureLegacyClones 先确认旧用户任务已转交，再开放新本地执行；完成后不再读取 PG。
func (r *LocalConversationRepository) ensureLegacyClones(ctx context.Context, user, workspace string) error {
	if r.PostgresRepository == nil {
		return nil
	}
	return r.handoffLegacyClones(ctx, user, workspace, false)
}

func (r *LocalConversationRepository) handoffLegacyClones(ctx context.Context, user, workspace string, refresh bool) error {
	var status struct{ Ready bool }
	if err := r.call(ctx, user, api.Request{Operation: "clone.legacy.status", WorkspaceID: workspace}, &status); err != nil {
		return err
	}
	if status.Ready && !refresh {
		return nil
	}
	if err := r.call(ctx, user, api.Request{Operation: "clone.legacy.begin", WorkspaceID: workspace}, nil); err != nil {
		return err
	}
	if err := r.beginLegacyCloneCutover(ctx, user); err != nil {
		return err
	}
	// running 先导入为执行预算占位，queued 只在整个用户迁移完成后可 claim。
	for _, running := range []bool{true, false} {
		if err := r.handoffLegacyClonePages(ctx, user, workspace, running, status.Ready); err != nil {
			return err
		}
	}
	return r.call(ctx, user, api.Request{Operation: "clone.legacy.finish", WorkspaceID: workspace}, nil)
}

func (r *LocalConversationRepository) handoffLegacyClonePages(ctx context.Context, user, workspace string, running, pendingOnly bool) error {
	cursor := ""
	for {
		records, err := r.legacyClonePage(ctx, user, cursor, running, pendingOnly)
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return nil
		}
		data, err := json.Marshal(records)
		if err != nil {
			return err
		}
		if err = r.call(ctx, user, api.Request{Operation: "clone.legacy.import", WorkspaceID: workspace, Value: data}, nil); err != nil {
			return err
		}
		// 只有 Sandbox 持久确认后才写迁移回执；断点重试沿用原 ID、requestId 和 digest。
		if err = r.acknowledgeLegacyClones(ctx, records); err != nil {
			return err
		}
		cursor = records[len(records)-1].ID
	}
}

// beginLegacyCloneCutover 在读取旧队列前提交用户迁移边界，不跨 Sandbox RPC 持有 PG 锁。
func (r *PostgresRepository) beginLegacyCloneCutover(ctx context.Context, user string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('repository-clone-cutover:' || $1,0))`, user); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_agent_repository_clone_cutovers(user_id) VALUES($1::uuid) ON CONFLICT DO NOTHING`, user); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) legacyClonePage(ctx context.Context, user, cursor string, running, pendingOnly bool) ([]legacyRepositoryClone, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+repositoryCloneColumns+`,migrated_at,migrated_state FROM workspace_agent_repository_clone_jobs WHERE user_id::text=$1 AND project_id<>'' AND id::text>$2 AND (state='running')=$3 AND (NOT $4 OR migrated_at IS NULL OR migrated_state='running') ORDER BY id LIMIT 100`, user, cursor, running, pendingOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	budget, err := clonebudget.LoadBudget()
	if err != nil {
		return nil, err
	}
	records := []legacyRepositoryClone{}
	for rows.Next() {
		var record legacyRepositoryClone
		targets := append(repositoryCloneScanTargets(&record.repositoryCloneRecord), &record.MigratedAt, &record.MigratedState)
		if err = rows.Scan(targets...); err != nil {
			return nil, err
		}
		record.BudgetTotal = budget.Total.String()
		records = append(records, record)
	}
	return records, rows.Err()
}

func (r *PostgresRepository) acknowledgeLegacyClones(ctx context.Context, records []legacyRepositoryClone) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, record := range records {
		// 比较源状态，旧 running 恰好完成时保留 pending，下一轮同步真实终态。
		_, err = tx.Exec(ctx, `UPDATE workspace_agent_repository_clone_jobs SET migrated_at=now(),migrated_state=$2 WHERE id=$1 AND user_id::text=$3 AND state=$2`, record.ID, record.State, record.UserID)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// LegacyProjectRepositoryCloneTransfer 复用原 worker 的监督生命周期，仅转交历史，不运行 Git。
// 用户转交前的数据库触发器同时保护不识别迁移列的旧 worker；历史源行及其实际结果保持不变。
// 全部源行有 migrated_at 且 migrated_state 不再为 running 后，可退役此适配器，原表仅保留审计。
type LegacyProjectRepositoryCloneTransfer struct {
	*LocalConversationRepository
	Principals RepositoryClonePrincipalResolver
}

func (r LegacyProjectRepositoryCloneTransfer) ClaimRepositoryClone(context.Context, string, time.Duration, time.Time) (repositoryCloneRecord, error) {
	return repositoryCloneRecord{}, ErrJobUnavailable
}

func (r LegacyProjectRepositoryCloneTransfer) InterruptExpiredRepositoryClones(ctx context.Context, now time.Time) error {
	pg := r.PostgresRepository
	if err := (ProjectRepositoryCloneQueue{PostgresRepository: pg}).InterruptExpiredRepositoryClones(ctx, now); err != nil {
		return err
	}
	var user string
	err := pg.pool.QueryRow(ctx, `SELECT user_id::text FROM workspace_agent_repository_clone_jobs WHERE project_id<>'' AND (migrated_at IS NULL OR migrated_state='running') GROUP BY user_id ORDER BY min(coalesce(migrated_at,'epoch'::timestamptz)),user_id LIMIT 1`).Scan(&user)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	principal, err := r.Principals.ResolveActivePrincipal(ctx, user)
	if err != nil {
		return err
	}
	for _, workspace := range principal.WorkspaceIDs {
		if principal.SubjectID == user && principal.CanAccessWorkspace(workspace) {
			return r.handoffLegacyClones(ctx, user, workspace, true)
		}
	}
	return ErrForbidden
}
