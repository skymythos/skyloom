package managed

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"

	"github.com/jackc/pgx/v5"
)

// SuspendWaitingRun checkpoints external-wait DAG state, increments wait_revision, accumulates
// active_elapsed_ms (freezing wall-clock computation during waits), and parks until wait_expires_at.
func (s *PostgresStore) SuspendWaitingRun(
	ctx context.Context,
	workspaceID, runID string,
	epoch uint64,
	params SuspendParams,
) error {
	epochI64, err := checkedEpoch(epoch)
	if err != nil {
		return err
	}
	dagJSON, err := json.Marshal(params.DAGState)
	if err != nil {
		return err
	}
	resJSON, err := json.Marshal(params.Result)
	if err != nil {
		return err
	}
	pendingJSON, err := marshalPendingApprovalJSON(params.PendingApproval)
	if err != nil {
		return err
	}
	delta := max(params.ElapsedDeltaMs, 0)
	const sql = `
WITH prior AS (
    SELECT workspace_id,run_id,cluster_id,sandbox_id,sandbox_incarnation,writer_epoch
    FROM managed_runs
    WHERE workspace_id = $7 AND run_id = $8 AND writer_epoch = $9
      AND state = 'running' AND lease_until > clock_timestamp()
      AND COALESCE((result_json->>'dagRevision')::bigint, 0) = COALESCE(($3::jsonb->>'dagRevision')::bigint, 0)
      AND NOT EXISTS (SELECT 1 FROM managed_sandbox_retirements r
                      WHERE r.cluster_id=managed_runs.cluster_id AND r.sandbox_id=$1)
    FOR UPDATE
), parked AS (
UPDATE managed_runs m
SET state = 'waiting',
    approval_grant_json = NULL,
    sandbox_id = $1,
    acp_session_id = CASE WHEN $1 = '' THEN '' ELSE acp_session_id END,
    shim_pid = CASE WHEN $1 = '' THEN 0 ELSE shim_pid END,
    dag_checkpoint = $2,
    result_json = CASE WHEN $1 = '' THEN $3::jsonb - 'nodeSessions' ELSE $3::jsonb END,
    active_elapsed_ms = active_elapsed_ms + $4,
    suspended_at = $5,
    wait_expires_at = $6,
    wait_revision = wait_revision + 1,
    wait_kind = $10,
    pending_approval_json = $11::jsonb,
    lease_until = NULL,
    updated_at = NOW()
FROM prior p
WHERE m.workspace_id=p.workspace_id AND m.run_id=p.run_id
RETURNING p.*
), retire AS (
    INSERT INTO managed_sandbox_retirements(cluster_id,sandbox_id,workspace_id,run_id,sandbox_incarnation,writer_epoch)
    SELECT cluster_id,sandbox_id,workspace_id,run_id,sandbox_incarnation,writer_epoch FROM parked
    WHERE $1 = '' AND sandbox_id <> '' ON CONFLICT DO NOTHING
)
SELECT 1 FROM parked`
	tag, err := s.query.Exec(ctx, sql,
		params.SandboxID, dagJSON, resJSON, delta,
		params.SuspendedAt.UTC(), params.WaitExpiresAt.UTC(),
		workspaceID, runID, epochI64, string(params.WaitKind), pendingJSON,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// AddActiveElapsed adds an active execution duration segment to active_elapsed_ms under writer_epoch.
func (s *PostgresStore) AddActiveElapsed(ctx context.Context, workspaceID, runID string, epoch uint64, deltaMs int64) error {
	if deltaMs <= 0 {
		return nil
	}
	epochI64, err := checkedEpoch(epoch)
	if err != nil {
		return err
	}
	const sql = `
UPDATE managed_runs
SET active_elapsed_ms = active_elapsed_ms + $1,
    updated_at = NOW()
WHERE workspace_id = $2 AND run_id = $3 AND writer_epoch = $4 AND state = 'running' AND lease_until > clock_timestamp()`
	tag, err := s.query.Exec(ctx, sql, deltaMs, workspaceID, runID, epochI64)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// ExpireWaitingRuns marks StateWaiting runs past wait_expires_at as StateFailed ("wait_expired").
func (s *PostgresStore) ExpireWaitingRuns(ctx context.Context, now time.Time, limit int) ([]RunRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	const selectSQL = `
SELECT ` + managedRunColumns + `
FROM managed_runs
WHERE state = 'waiting'
  AND wait_kind NOT IN ('idle_warm', 'idle_cold')
  AND wait_expires_at IS NOT NULL
  AND wait_expires_at <= $1
ORDER BY wait_expires_at ASC
LIMIT $2
FOR UPDATE SKIP LOCKED`
	rows, err := s.query.Query(ctx, selectSQL, now.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var expired []RunRecord
	for rows.Next() {
		rec, scanErr := scanRun(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		expired = append(expired, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]RunRecord, 0, len(expired))
	for _, rec := range expired {
		updated, updErr := s.expireSingleWaitingRun(ctx, rec, now.UTC())
		if errors.Is(updErr, pgx.ErrNoRows) {
			continue
		}
		if updErr != nil {
			return nil, updErr
		}
		out = append(out, updated)
	}
	return out, nil
}

func (s *PostgresStore) expireSingleWaitingRun(ctx context.Context, rec RunRecord, now time.Time) (RunRecord, error) {
	markExpiredNodesFailed(&rec, now)
	resJSON, err := json.Marshal(rec.Result)
	if err != nil {
		return RunRecord{}, err
	}
	sql := `
UPDATE managed_runs
SET state = 'failed',
    error_message = 'wait_expired',
    writer_epoch = writer_epoch + 1,
    lease_until = NULL,
    suspended_at = NULL,
    wait_expires_at = NULL,
    wait_kind = '',
    pending_approval_json = '{}'::jsonb,
    result_json = $1,
    updated_at = NOW()
WHERE workspace_id = $2 AND run_id = $3 AND state = 'waiting'
  AND wait_revision = $4 AND writer_epoch = $5 AND wait_kind = $6
  AND wait_expires_at = $7 AND wait_expires_at <= $8
RETURNING ` + managedRunColumns
	return scanRun(s.query.QueryRow(ctx, sql, resJSON, rec.WorkspaceID, rec.RunID,
		safeInt64(rec.WaitRevision), safeInt64(rec.WriterEpoch), string(rec.WaitKind), rec.WaitExpiresAt, now))
}

func markExpiredNodesFailed(rec *RunRecord, now time.Time) {
	if rec.Result.Nodes == nil {
		return
	}
	for id, nr := range rec.Result.Nodes {
		if nr.State != string(StateWaiting) {
			continue
		}
		nr.State = string(StateFailed)
		nr.Error = "wait_expired"
		nr.FinishedAt = now
		rec.Result.Nodes[id] = nr
	}
}

func (s *PostgresStore) advanceToolApproval(ctx context.Context, workspaceID, runID string, expected toolApprovalGrant) (bool, error) {
	current, err := expected.jsonValue()
	if err != nil || current == nil {
		return false, err
	}
	next, err := expected.next().jsonValue()
	if err != nil {
		return false, err
	}
	const sql = `
UPDATE managed_runs
SET approval_grant_json = $1::jsonb
WHERE workspace_id = $2 AND run_id = $3 AND writer_epoch = $4 AND wait_revision = $5
  AND state = 'running' AND lease_until > clock_timestamp()
  AND approval_grant_json = $6::jsonb`
	tag, err := s.query.Exec(ctx, sql, next, workspaceID, runID, expected.WriterEpoch, expected.WaitRevision, current)
	return tag.RowsAffected() == 1, err
}

func (s *PostgresStore) ConsumeMCPApproval(ctx context.Context, call api.ManagedToolCall) (bool, error) {
	if !call.Valid() || call.ServerName == "fusion-managed" {
		return false, nil
	}
	const sql = `
WITH candidate AS (
    SELECT run_id, approval_grant_json FROM managed_runs
    WHERE workspace_id = $1 AND domain = 'session' AND state = 'running' AND lease_until > clock_timestamp()
      AND spec_json #>> '{workspaceScope,userId}' = $2 AND approval_grant_json IS NOT NULL
      AND approval_grant_json->>'serverName' = $3 AND approval_grant_json->>'toolName' = $4
      AND approval_grant_json->>'argumentsHash' = $5 AND approval_grant_json->'confirmed' = 'true'::jsonb
      AND approval_grant_json->>'approvalId' <> ''
      AND approval_grant_json->>'writerEpoch' = writer_epoch::text
      AND approval_grant_json->>'waitRevision' = wait_revision::text
)
UPDATE managed_runs
SET approval_grant_json = NULL
WHERE workspace_id = $1 AND state = 'running' AND lease_until > clock_timestamp()
  AND (run_id,approval_grant_json) = (SELECT run_id,approval_grant_json FROM candidate)
  AND approval_grant_json->>'writerEpoch' = writer_epoch::text
  AND approval_grant_json->>'waitRevision' = wait_revision::text`
	tag, err := s.query.Exec(ctx, sql, call.WorkspaceID, call.SessionID, call.ServerName, call.ToolName, call.ArgumentsHash)
	return tag.RowsAffected() == 1, err
}
