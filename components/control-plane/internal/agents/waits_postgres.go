package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

// waitsSchema 建立等待项表。主键不含代次；(workspace_id,status) 索引服务待办箱。
const waitsSchema = `CREATE TABLE IF NOT EXISTS cowork_waits(workspace_id text NOT NULL,run_id text NOT NULL,node_id text NOT NULL,approvers jsonb NOT NULL,
 status text NOT NULL DEFAULT 'open' CHECK(status IN ('open','approved','rejected','closed')),decided_by text NOT NULL DEFAULT '',decided_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,run_id,node_id));
 CREATE INDEX IF NOT EXISTS cowork_waits_status ON cowork_waits(workspace_id,status);`

const waitColumns = `w.run_id,w.node_id,w.approvers,w.status,w.decided_by,w.decided_at,w.created_at`

// scanWait 读取 waitColumns 和 extra 列。没有行时返回 ErrNotFound。
func scanWait(row pgx.Row, w *Wait, extra ...any) error {
	err := row.Scan(append([]any{&w.RunID, &w.NodeID, &w.Approvers, &w.Status, &w.DecidedBy, &w.DecidedAt, &w.CreatedAt}, extra...)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	w.ID = waitID(w.RunID, w.NodeID)
	return err
}

// ListWaits 返回 open 等待项，按创建时间排序，最多 200 条。
func (s PostgresStore) ListWaits(ctx context.Context, workspace, actor string, admin bool) ([]Wait, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+waitColumns+`,r.body->>'definitionId',COALESCE(r.body->>'definitionName',''),`+waitStepName+`
 FROM cowork_waits w JOIN cowork_dag_runs r ON r.workspace_id=w.workspace_id AND r.id=w.run_id
 WHERE w.workspace_id=$1 AND w.status='open' AND ($3 OR w.approvers ? $2) ORDER BY w.created_at,w.run_id,w.node_id LIMIT 200`, workspace, actor, admin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	waits := []Wait{}
	for rows.Next() {
		w := Wait{WorkspaceID: workspace}
		if err = scanWait(rows, &w, &w.DefinitionID, &w.DefinitionName, &w.StepName); err != nil {
			return nil, err
		}
		waits = append(waits, w)
	}
	return waits, rows.Err()
}

// observeWaits 关闭旧审批项；历史 v1 waiting 运行仍按创建者的当前权限自动恢复，
// 而带外部长等待检查点（HasExternalWait）的 v2 运行只在外部回执到来或超时后恢复。
func observeWaits(ctx context.Context, tx pgx.Tx, run automation.Run) error {
	if err := closeWaits(ctx, tx, run.WorkspaceID, run.ID); err != nil {
		return err
	}
	if run.Status != automation.StatusWaiting || automation.HasExternalWait(run) {
		return nil
	}
	generation := runGeneration(run)
	payload, err := json.Marshal(recoveryPayload{Generation: generation})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO execution_recovery_commands(workspace_id,kind,run_id,command_id,actor_id,expected_generation,payload,fingerprint) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
		run.WorkspaceID, agentsRecoveryKind, run.ID, "resume-without-approval:"+run.ID+":g"+strconv.FormatUint(generation, 10), run.CreatedBy, generation, payload, recovery.Fingerprint(run.CreatedBy, payload))
	return err
}

// QueueLegacyWaits 在升级后为已存在的 waiting 运行补恢复命令；每代最多一次。
func (s PostgresStore) QueueLegacyWaits(ctx context.Context) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT r.body FROM cowork_dag_runs r WHERE r.status='waiting'
 AND NOT EXISTS(SELECT 1 FROM execution_recovery_commands c WHERE c.workspace_id=r.workspace_id AND c.kind='agents' AND c.run_id=r.id
 AND c.expected_generation=COALESCE(NULLIF((r.body->>'executionGeneration')::bigint,0),1) AND c.command_id LIKE 'resume-without-approval:%')
 ORDER BY r.id LIMIT 100 FOR UPDATE OF r SKIP LOCKED`)
	if err != nil {
		return err
	}
	runs, err := listJSON[automation.Run](rows)
	if err != nil {
		return err
	}
	for _, run := range runs {
		if automation.HasExternalWait(run) {
			if err := closeWaits(ctx, tx, run.WorkspaceID, run.ID); err != nil {
				return err
			}
			continue
		}
		if err := observeWaits(ctx, tx, run); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// closeWaits 关闭 Run 的 open 等待项。已有的决定保持不变。
func closeWaits(ctx context.Context, tx pgx.Tx, workspace, runID string) error {
	_, err := tx.Exec(ctx, `UPDATE cowork_waits SET status='closed',decided_at=now() WHERE workspace_id=$1 AND run_id=$2 AND status='open'`, workspace, runID)
	return err
}

// cancelRun 把未结束的 Run 改为 canceling，并在同一事务中关闭它的 open 等待项。
// failure 不为空时写入 Run，Worker 之后报告的空 Failure 不会覆盖它。Run 不能取消时返回 false。
func cancelRun(ctx context.Context, tx pgx.Tx, workspace, id string, at time.Time, failure string) (bool, error) {
	patch := map[string]any{"status": "canceling", "updatedAt": at, "suspendedAt": nil, "waitExpiresAt": nil}
	if failure != "" {
		patch["failure"] = failure
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `UPDATE cowork_dag_runs SET status='canceling',suspended_at=NULL,wait_expires_at=NULL,body=body || $3::jsonb WHERE workspace_id=$1 AND id=$2 AND status IN ('queued','running','waiting')`, workspace, id, raw)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	return true, closeWaits(ctx, tx, workspace, id)
}
