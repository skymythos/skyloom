package agentsservice

import (
	"context"
	"encoding/json"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

const externalWaitsSchema = `
 ALTER TABLE cowork_dag_runs
   ADD COLUMN IF NOT EXISTS active_elapsed_ms bigint NOT NULL DEFAULT 0,
   ADD COLUMN IF NOT EXISTS suspended_at timestamptz,
   ADD COLUMN IF NOT EXISTS wait_expires_at timestamptz,
   ADD COLUMN IF NOT EXISTS wait_revision bigint NOT NULL DEFAULT 0;
 CREATE INDEX IF NOT EXISTS cowork_dag_runs_wait_expiry
   ON cowork_dag_runs(wait_expires_at)
   WHERE status = 'waiting' AND wait_expires_at IS NOT NULL;`

// ExpireWaitingRuns marks external-wait runs past wait_expires_at as failed/wait_expired
// under row locks so multiple control-plane replicas never double-expire the same run.
func (s PostgresStore) ExpireWaitingRuns(ctx context.Context, now time.Time, limit int) ([]automation.Run, error) {
	if limit <= 0 {
		limit = 50
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT body FROM cowork_dag_runs
 WHERE status='waiting' AND wait_expires_at IS NOT NULL AND wait_expires_at <= $1
 ORDER BY wait_expires_at ASC LIMIT $2 FOR UPDATE SKIP LOCKED`, now.UTC(), limit)
	if err != nil {
		return nil, err
	}
	candidates, err := listJSON[automation.Run](rows)
	if err != nil {
		return nil, err
	}
	expired := make([]automation.Run, 0, len(candidates))
	for _, run := range candidates {
		updated := expireWaitingRunProjection(run, now.UTC())
		if err := persistExpiredWaitingRun(ctx, tx, updated); err != nil {
			return nil, err
		}
		expired = append(expired, updated)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return expired, nil
}

func expireWaitingRunProjection(run automation.Run, now time.Time) automation.Run {
	run.Status = "failed"
	run.Failure = "wait_expired"
	run.SuspendedAt = nil
	run.WaitExpiresAt = nil
	run.UpdatedAt = now
	nodes := append([]automation.NodeResult(nil), run.Nodes...)
	for i := range nodes {
		if nodes[i].Status != automation.StatusWaiting {
			continue
		}
		nodes[i].Status = "failed"
		nodes[i].Error = "wait_expired"
		nodes[i].FinishedAt = now
	}
	run.Nodes = nodes
	return run
}

func persistExpiredWaitingRun(ctx context.Context, tx pgx.Tx, run automation.Run) error {
	raw, err := json.Marshal(run)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE cowork_dag_runs
 SET status='failed', suspended_at=NULL, wait_expires_at=NULL, body=$3
 WHERE workspace_id=$1 AND id=$2 AND status='waiting'`,
		run.WorkspaceID, run.ID, raw)
	if err != nil || tag.RowsAffected() != 1 {
		return err
	}
	return observeRun(ctx, tx, run, nil)
}
