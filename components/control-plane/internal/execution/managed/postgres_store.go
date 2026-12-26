package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// PostgresStore implements Store over PostgreSQL managed_runs, run_transcript_segments, and managed_run_invocations.
type PostgresStore struct {
	query pgQuerier
}

// NewPostgresStore returns a PostgresStore backed by pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{query: pool}
}

// CreateOrGetRun atomically inserts a new queued run or fetches the existing record on conflict.
func (s *PostgresStore) CreateOrGetRun(ctx context.Context, spec RunSpec) (RunRecord, bool, error) {
	if err := spec.Validate(); err != nil {
		return RunRecord{}, false, err
	}
	specJSON, err := json.Marshal(spec.RedactedCopy())
	if err != nil {
		return RunRecord{}, false, err
	}
	initSB := strings.TrimSpace(spec.InitialSandboxID)
	initInc := 0
	if initSB != "" {
		initInc = 1
	}
	const insertSQL = `
INSERT INTO managed_runs (workspace_id, run_id, domain, cluster_id, state, sandbox_id, sandbox_incarnation, spec_json)
SELECT $1::text, $2::text, $3::text, $4::text, 'queued', $5::text, $6::integer, $7::jsonb
WHERE NOT EXISTS (SELECT 1 FROM managed_sandbox_retirements WHERE cluster_id=$4 AND sandbox_id=$5)
ON CONFLICT (workspace_id, run_id) DO NOTHING`
	tag, err := s.query.Exec(ctx, insertSQL, spec.WorkspaceID, spec.RunID, string(spec.Domain), spec.ClusterID, initSB, initInc, specJSON)
	if err != nil {
		return RunRecord{}, false, err
	}
	rec, err := s.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	if err != nil {
		return RunRecord{}, false, err
	}
	return rec, tag.RowsAffected() > 0, nil
}

// GetRun retrieves a RunRecord by primary key.
func (s *PostgresStore) GetRun(ctx context.Context, workspaceID, runID string) (RunRecord, error) {
	sql := `SELECT ` + managedRunColumns + ` FROM managed_runs WHERE workspace_id = $1 AND run_id = $2`
	rec, err := scanRun(s.query.QueryRow(ctx, sql, workspaceID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return RunRecord{}, ErrRunNotFound
	}
	return rec, err
}

func (s *PostgresStore) LookupSandboxOwner(ctx context.Context, clusterID, sandboxID string) (string, string, bool, error) {
	sbID := strings.TrimSpace(sandboxID)
	if sbID == "" {
		return "", "", false, nil
	}
	const sql = `
SELECT workspace_id, COALESCE(spec_json->>'actorUserId', '')
FROM managed_runs
WHERE sandbox_id = $1 AND ($2 = '' OR cluster_id = $2)
ORDER BY updated_at DESC
LIMIT 1`
	var workspaceID, actorUserID string
	err := s.query.QueryRow(ctx, sql, sbID, strings.TrimSpace(clusterID)).Scan(&workspaceID, &actorUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return workspaceID, actorUserID, true, nil
}

// ClaimNextRun atomically claims one queued or lease-expired run using FOR UPDATE SKIP LOCKED.
func (s *PostgresStore) ClaimNextRun(ctx context.Context, owner string, leaseTTL time.Duration, _ time.Time) (RunRecord, bool, error) {
	const claimSQL = `
WITH queued_candidate AS (
    SELECT workspace_id, run_id, created_at AS due, 0 AS rank
    FROM managed_runs
    WHERE state = 'queued'
    ORDER BY created_at, workspace_id, run_id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
),
expired_candidate AS (
    SELECT workspace_id, run_id, lease_until AS due, 1 AS rank
    FROM managed_runs
    WHERE state = 'running'
      AND lease_until IS NOT NULL
      AND lease_until <= statement_timestamp()
    ORDER BY lease_until, created_at, workspace_id, run_id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
),
candidate AS (
    SELECT * FROM queued_candidate
    UNION ALL
    SELECT * FROM expired_candidate
    ORDER BY due, rank
    LIMIT 1
)
UPDATE managed_runs m
SET state = 'running',
    lease_owner = $1,
    lease_until = statement_timestamp() + $2::bigint * INTERVAL '1 microsecond',
    writer_epoch = m.writer_epoch + 1,
    updated_at = statement_timestamp()
FROM candidate
WHERE m.workspace_id = candidate.workspace_id AND m.run_id = candidate.run_id
RETURNING ` + managedRunColumnsM
	rec, err := scanRun(s.query.QueryRow(ctx, claimSQL, owner, leaseTTL.Microseconds()))
	if errors.Is(err, pgx.ErrNoRows) {
		return RunRecord{}, false, nil
	}
	if err != nil {
		return RunRecord{}, false, err
	}
	return rec, true, nil
}

// RenewLease extends lease_until under writer_epoch CAS.
func (s *PostgresStore) RenewLease(ctx context.Context, workspaceID, runID, owner string, epoch uint64, leaseUntil time.Time) error {
	epochI64, err := checkedEpoch(epoch)
	if err != nil {
		return err
	}
	const sql = `
UPDATE managed_runs
SET lease_until = $1, updated_at = NOW()
WHERE workspace_id = $2 AND run_id = $3 AND writer_epoch = $4 AND lease_owner = $5 AND state = 'running' AND lease_until > clock_timestamp()`
	tag, err := s.query.Exec(ctx, sql, leaseUntil.UTC(), workspaceID, runID, epochI64, owner)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// SaveCheckpoint updates sandbox, incarnation, session, cursor, and DAG state guarded by writer_epoch.
func (s *PostgresStore) SaveCheckpoint(ctx context.Context, workspaceID, runID string, epoch uint64, cp Checkpoint) error {
	epochI64, err := checkedEpoch(epoch)
	if err != nil {
		return err
	}
	dagArg, nodeSessionsArg, err := marshalCheckpointJSON(cp)
	if err != nil {
		return err
	}
	var resultArg any
	var expectedRevision int64
	if cp.dagResult != nil {
		next, err := checkedEpoch(cp.dagResult.Revision)
		if err != nil || next <= 0 {
			return ErrLeaseLost
		}
		expectedRevision = next - 1
		resultJSON, err := json.Marshal(cp.dagResult)
		if err != nil {
			return err
		}
		resultArg = resultJSON
	}
	const sql = `
UPDATE managed_runs
SET sandbox_id = $1::text,
    acp_session_id = CASE
        WHEN $2::integer > sandbox_incarnation THEN $3::text
        WHEN $3::text <> '' THEN $3::text
        ELSE acp_session_id
    END,
    shim_pid = CASE
        WHEN $2::integer > sandbox_incarnation THEN $4::bigint
        WHEN $4::bigint > 0 THEN $4::bigint
        ELSE shim_pid
    END,
    sandbox_incarnation = GREATEST(sandbox_incarnation, $2::integer),
    cursor_seq = GREATEST(cursor_seq, $5::bigint),
    dag_checkpoint = COALESCE($6::jsonb, dag_checkpoint),
    result_json = (CASE
        WHEN $10::jsonb IS NOT NULL THEN COALESCE(result_json, '{}'::jsonb) || jsonb_build_object('nodeSessions', $10::jsonb)
        WHEN $2::integer > sandbox_incarnation THEN COALESCE(result_json, '{}'::jsonb) - 'nodeSessions'
        ELSE result_json
    END) || COALESCE($11::jsonb, '{}'::jsonb),
    updated_at = NOW()
WHERE workspace_id = $7::text AND run_id = $8::text AND writer_epoch = $9::bigint
  AND state = 'running' AND lease_until > clock_timestamp()
  AND NOT EXISTS (SELECT 1 FROM managed_sandbox_retirements r
                  WHERE r.cluster_id = managed_runs.cluster_id AND r.sandbox_id = $1)
  AND ($11::jsonb IS NOT NULL OR $6::jsonb IS NULL OR COALESCE((result_json->>'dagRevision')::bigint, 0) = 0)
  AND ($11::jsonb IS NULL OR (COALESCE((result_json->>'dagRevision')::bigint, 0) = $12::bigint
            OR ((result_json->>'dagRevision')::bigint = $12::bigint + 1
                AND dag_checkpoint = $6::jsonb AND result_json = result_json || $11::jsonb)))`
	tag, err := s.query.Exec(ctx, sql, cp.SandboxID, cp.SandboxIncarnation, cp.ACPSessionID, int64(cp.ShimPID), safeInt64(cp.CursorSeq), dagArg, workspaceID, runID, epochI64, nodeSessionsArg, resultArg, expectedRevision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return transcriptstore.ErrStaleEpoch
	}
	return nil
}

func marshalCheckpointJSON(cp Checkpoint) (any, any, error) {
	var dagArg, nodeSessionsArg any
	if cp.DAGState != nil {
		dagJSON, err := json.Marshal(cp.DAGState)
		if err != nil {
			return nil, nil, err
		}
		dagArg = dagJSON
	}
	if cp.NodeSessions != nil {
		sessJSON, err := json.Marshal(cp.NodeSessions)
		if err != nil {
			return nil, nil, err
		}
		nodeSessionsArg = sessJSON
	}
	return dagArg, nodeSessionsArg, nil
}

// CompleteRun finalizes an epoch-matched run with StateCompleted.
func (s *PostgresStore) CompleteRun(ctx context.Context, workspaceID, runID string, epoch uint64, res RunResult) error {
	return s.finishRun(ctx, workspaceID, runID, epoch, StateCompleted, "", res)
}

// FailRun finalizes an epoch-matched run with StateFailed.
func (s *PostgresStore) FailRun(ctx context.Context, workspaceID, runID string, epoch uint64, msg string, res RunResult) error {
	return s.finishRun(ctx, workspaceID, runID, epoch, StateFailed, msg, res)
}

func (s *PostgresStore) finishRun(ctx context.Context, workspaceID, runID string, epoch uint64, state RunState, msg string, res RunResult) error {
	epochI64, err := checkedEpoch(epoch)
	if err != nil {
		return err
	}
	resJSON, err := json.Marshal(res)
	if err != nil {
		return err
	}
	const sql = `
UPDATE managed_runs
SET state = $1,
    error_message = $2,
    result_json = $3,
    lease_until = NULL,
    suspended_at = NULL,
    wait_expires_at = NULL,
    wait_kind = '',
    pending_approval_json = '{}'::jsonb,
    updated_at = NOW()
WHERE workspace_id = $4 AND run_id = $5 AND writer_epoch = $6 AND state = 'running'
  AND lease_until > clock_timestamp()
  AND COALESCE((result_json->>'dagRevision')::bigint, 0) = $7::bigint`
	tag, err := s.query.Exec(ctx, sql, string(state), msg, resJSON, workspaceID, runID, epochI64, safeInt64(res.DAGRevision))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// CancelRun fences any active worker by incrementing writer_epoch and transitioning to StateCanceled.
func (s *PostgresStore) CancelRun(ctx context.Context, workspaceID, runID string, msg string) (RunRecord, error) {
	const sql = `
UPDATE managed_runs
SET state = CASE WHEN state IN ('completed', 'failed', 'canceled') THEN state ELSE 'canceled' END,
    error_message = CASE WHEN state IN ('completed', 'failed', 'canceled') THEN error_message ELSE $1 END,
    writer_epoch = CASE WHEN state IN ('completed', 'failed', 'canceled') THEN writer_epoch ELSE writer_epoch + 1 END,
    lease_until = NULL,
    suspended_at = NULL,
    wait_expires_at = NULL,
    wait_kind = CASE WHEN state IN ('completed', 'failed', 'canceled') THEN wait_kind ELSE '' END,
    pending_approval_json = CASE WHEN state IN ('completed', 'failed', 'canceled') THEN pending_approval_json ELSE '{}'::jsonb END,
    updated_at = NOW()
WHERE workspace_id = $2 AND run_id = $3
RETURNING ` + managedRunColumns
	rec, err := scanRun(s.query.QueryRow(ctx, sql, msg, workspaceID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return RunRecord{}, ErrRunNotFound
	}
	return rec, err
}

// ParkWaitingRun suspends the run into StateWaiting pending external child task completion.
func (s *PostgresStore) ParkWaitingRun(ctx context.Context, workspaceID, runID string, epoch uint64, sandboxID string, dagState map[string]dagengine.State, wait ...InvocationRecord) error {
	epochI64, err := checkedEpoch(epoch)
	if err != nil {
		return err
	}
	dagJSON, err := json.Marshal(dagState)
	if err != nil {
		return err
	}
	waitJSON, err := json.Marshal(childWaitForInvocation(wait))
	if err != nil {
		return err
	}

	const sql = `
WITH prior AS (
    SELECT workspace_id,run_id,cluster_id,sandbox_id,sandbox_incarnation,writer_epoch
    FROM managed_runs
    WHERE workspace_id = $3 AND run_id = $4 AND writer_epoch = $5
      AND state = 'running' AND lease_until > clock_timestamp()
      AND NOT EXISTS (SELECT 1 FROM managed_sandbox_retirements r
                      WHERE r.cluster_id=managed_runs.cluster_id AND r.sandbox_id=$1)
    FOR UPDATE
), parked AS (
UPDATE managed_runs m
SET state = 'waiting',
    wait_kind = 'child_task',
    wait_revision = wait_revision + 1,
    sandbox_id = $1,
    acp_session_id = CASE WHEN $1 = '' THEN '' ELSE m.acp_session_id END,
    shim_pid = CASE WHEN $1 = '' THEN 0 ELSE m.shim_pid END,
    result_json = (CASE WHEN $1 = '' THEN COALESCE(m.result_json, '{}'::jsonb) - 'nodeSessions' ELSE m.result_json END)
        - 'childWait' || CASE WHEN $6::jsonb = 'null'::jsonb THEN '{}'::jsonb
                         ELSE jsonb_build_object('childWait', $6::jsonb || jsonb_build_object('revision', m.wait_revision + 1)) END,
    dag_checkpoint = $2,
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
	tag, err := s.query.Exec(ctx, sql, sandboxID, dagJSON, workspaceID, runID, epochI64, waitJSON)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// RecordInvocation inserts an idempotent invocation record and returns the persisted row.
func (s *PostgresStore) RecordInvocation(ctx context.Context, inv InvocationRecord) (InvocationRecord, error) {
	if inv.State == "" {
		inv.State = InvocationPending
	}
	resJSON := inv.ResultJSON
	if len(resJSON) == 0 {
		resJSON = []byte("{}")
	}
	const sql = `
INSERT INTO managed_run_invocations (workspace_id, parent_run_id, node_id, attempt, idempotency_key, child_task_id, state, result_json)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (idempotency_key) DO UPDATE SET updated_at = managed_run_invocations.updated_at
RETURNING workspace_id, parent_run_id, node_id, attempt, idempotency_key, child_task_id, state, result_json, created_at, updated_at`
	var out InvocationRecord
	var state string
	err := s.query.QueryRow(ctx, sql,
		inv.WorkspaceID, inv.ParentRunID, inv.NodeID, inv.Attempt, inv.IdempotencyKey, inv.ChildTaskID, string(inv.State), resJSON,
	).Scan(&out.WorkspaceID, &out.ParentRunID, &out.NodeID, &out.Attempt, &out.IdempotencyKey, &out.ChildTaskID, &state, &out.ResultJSON, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return InvocationRecord{}, err
	}
	out.State = InvocationState(state)
	return out, nil
}

// ListInvocations returns child task invocations associated with one parent run.
func (s *PostgresStore) ListInvocations(ctx context.Context, workspaceID, parentRunID string) ([]InvocationRecord, error) {
	const sql = `
SELECT workspace_id, parent_run_id, node_id, attempt, idempotency_key, child_task_id, state, result_json, created_at, updated_at
FROM managed_run_invocations
WHERE workspace_id = $1 AND parent_run_id = $2
ORDER BY created_at ASC`
	rows, err := s.query.Query(ctx, sql, workspaceID, parentRunID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InvocationRecord
	for rows.Next() {
		var inv InvocationRecord
		var state string
		if err := rows.Scan(&inv.WorkspaceID, &inv.ParentRunID, &inv.NodeID, &inv.Attempt, &inv.IdempotencyKey, &inv.ChildTaskID, &state, &inv.ResultJSON, &inv.CreatedAt, &inv.UpdatedAt); err != nil {
			return nil, err
		}
		inv.State = InvocationState(state)
		out = append(out, inv)
	}
	return out, rows.Err()
}

// CommitSegment commits a Claim Check S3 segment pointer atomically gated on writer_epoch.
func (s *PostgresStore) CommitSegment(ctx context.Context, meta transcriptstore.SegmentMeta) error {
	epochI64, err := checkedEpoch(meta.Key.WriterEpoch)
	if err != nil {
		return err
	}
	const sql = `
WITH epoch_gate AS (
    SELECT writer_epoch FROM managed_runs WHERE workspace_id = $1::text AND run_id = $2::text
)
INSERT INTO run_transcript_segments (
    workspace_id, run_id, node_id, attempt, segment_index, first_seq, last_seq,
    object_key, byte_length, uncompressed_bytes, sha256_hex, writer_epoch
)
SELECT $1::text, $2::text, $3::text, $4::integer, $5::integer, $6::bigint, $7::bigint, $8::text, $9::bigint, $10::bigint, $11::text, $12::bigint
FROM epoch_gate
WHERE $12::bigint >= epoch_gate.writer_epoch
ON CONFLICT (workspace_id, run_id, node_id, attempt, segment_index) DO UPDATE SET
    first_seq = EXCLUDED.first_seq,
    last_seq = EXCLUDED.last_seq,
    object_key = EXCLUDED.object_key,
    byte_length = EXCLUDED.byte_length,
    uncompressed_bytes = EXCLUDED.uncompressed_bytes,
    sha256_hex = EXCLUDED.sha256_hex,
    writer_epoch = EXCLUDED.writer_epoch
WHERE EXCLUDED.writer_epoch >= run_transcript_segments.writer_epoch`
	tag, err := s.query.Exec(ctx, sql,
		meta.Key.WorkspaceID, meta.Key.RunID, meta.Key.NodeID, meta.Key.Attempt, meta.SegIndex,
		safeInt64(meta.SeqStart), safeInt64(meta.SeqEnd), meta.ObjectKey, meta.ByteLength,
		meta.UncompressedBytes, meta.SHA256, epochI64,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: segment epoch %d fenced by run %s", transcriptstore.ErrStaleEpoch, meta.Key.WriterEpoch, meta.Key.RunID)
	}
	return nil
}

// ListSegments returns ordered transcript segment pointers for replay.
func (s *PostgresStore) ListSegments(ctx context.Context, workspaceID, runID, nodeID string, attempt int) ([]transcriptstore.SegmentMeta, error) {
	const sql = `
SELECT workspace_id, run_id, node_id, attempt, segment_index, first_seq, last_seq,
       object_key, byte_length, uncompressed_bytes, sha256_hex, writer_epoch
FROM run_transcript_segments
WHERE workspace_id = $1 AND run_id = $2 AND node_id = $3 AND attempt = $4
ORDER BY first_seq ASC, segment_index ASC`
	return s.querySegmentList(ctx, sql, workspaceID, runID, nodeID, attempt)
}
