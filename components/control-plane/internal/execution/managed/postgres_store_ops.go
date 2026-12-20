package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ResumeWaitingRun transitions a StateWaiting run to StateQueued and stores the human reply/approval message.
func (s *PostgresStore) ResumeWaitingRun(ctx context.Context, workspaceID, runID, message string) (RunRecord, bool, error) {
	const sql = `
UPDATE managed_runs
SET state = 'queued',
    wait_kind = '',
    lease_owner = '',
    lease_until = NULL,
    suspended_at = NULL,
    wait_expires_at = NULL,
    result_json = COALESCE(result_json, '{}'::jsonb) || jsonb_build_object('pendingInput', $1::text),
    updated_at = NOW()
WHERE workspace_id = $2 AND run_id = $3 AND state = 'waiting' AND wait_kind IN ('', 'child_task')
RETURNING ` + managedRunColumns
	rec, err := scanRun(s.query.QueryRow(ctx, sql, message, workspaceID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		existing, getErr := s.GetRun(ctx, workspaceID, runID)
		if getErr != nil {
			return RunRecord{}, false, getErr
		}
		return existing, false, nil
	}
	if err != nil {
		return RunRecord{}, false, err
	}
	return rec, true, nil
}

// SaveBundleKey persists the S3 bundle backup key inside result_json under writer_epoch fencing.
func (s *PostgresStore) SaveBundleKey(ctx context.Context, workspaceID, runID string, epoch uint64, bundleKey string) error {
	epochI64, err := checkedEpoch(epoch)
	if err != nil {
		return err
	}
	const sql = `
UPDATE managed_runs
SET result_json = COALESCE(result_json, '{}'::jsonb) || jsonb_build_object('bundleObjectKey', $1::text),
    updated_at = NOW()
WHERE workspace_id = $2 AND run_id = $3 AND writer_epoch = $4 AND state = 'running' AND lease_until > clock_timestamp()`
	tag, err := s.query.Exec(ctx, sql, bundleKey, workspaceID, runID, epochI64)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// SaveTraceParent stores the OTel W3C traceparent inside result_json under writer_epoch fencing.
func (s *PostgresStore) SaveTraceParent(ctx context.Context, workspaceID, runID string, epoch uint64, traceParent string) error {
	epochI64, err := checkedEpoch(epoch)
	if err != nil {
		return err
	}
	const sql = `
UPDATE managed_runs
SET result_json = COALESCE(result_json, '{}'::jsonb) || jsonb_build_object('traceParent', $1::text),
    updated_at = NOW()
WHERE workspace_id = $2 AND run_id = $3 AND writer_epoch = $4`
	tag, err := s.query.Exec(ctx, sql, traceParent, workspaceID, runID, epochI64)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// ListRunSegments returns all ordered transcript segments across nodes and attempts for one run.
func (s *PostgresStore) ListRunSegments(ctx context.Context, workspaceID, runID string) ([]transcriptstore.SegmentMeta, error) {
	const sql = `
SELECT workspace_id, run_id, node_id, attempt, segment_index, first_seq, last_seq,
       object_key, byte_length, uncompressed_bytes, sha256_hex, writer_epoch
FROM run_transcript_segments
WHERE workspace_id = $1 AND run_id = $2
ORDER BY first_seq ASC, attempt ASC, segment_index ASC`
	return s.querySegmentList(ctx, sql, workspaceID, runID)
}

func (s *PostgresStore) querySegmentList(ctx context.Context, sql string, args ...any) ([]transcriptstore.SegmentMeta, error) {
	rows, err := s.query.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []transcriptstore.SegmentMeta
	for rows.Next() {
		meta, scanErr := scanSegmentMeta(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, meta)
	}
	return out, rows.Err()
}

func scanSegmentMeta(rows pgx.Rows) (transcriptstore.SegmentMeta, error) {
	var meta transcriptstore.SegmentMeta
	var seqStart, seqEnd, epoch int64
	err := rows.Scan(
		&meta.Key.WorkspaceID, &meta.Key.RunID, &meta.Key.NodeID, &meta.Key.Attempt,
		&meta.SegIndex, &seqStart, &seqEnd, &meta.ObjectKey,
		&meta.ByteLength, &meta.UncompressedBytes, &meta.SHA256, &epoch,
	)
	if err != nil {
		return transcriptstore.SegmentMeta{}, err
	}
	meta.SeqStart = nonNegativeUint64(seqStart)
	meta.SeqEnd = nonNegativeUint64(seqEnd)
	meta.Key.WriterEpoch = nonNegativeUint64(epoch)
	meta.RecordCount = safeRecordCount(meta.SeqStart, meta.SeqEnd)
	return meta, nil
}

func safeRecordCount(start, end uint64) int {
	if end < start || end == 0 {
		return 0
	}
	diff := end - start
	if diff >= uint64(math.MaxInt) {
		return math.MaxInt
	}
	return int(diff) + 1
}

const (
	managedRunColumns = `workspace_id, run_id, domain, cluster_id, state, lease_owner, lease_until,
       writer_epoch, sandbox_id, sandbox_incarnation, acp_session_id, shim_pid, cursor_seq,
       dag_checkpoint, spec_json, result_json, error_message,
       active_elapsed_ms, suspended_at, wait_expires_at, wait_revision, created_at, updated_at, wait_kind, pending_approval_json, approval_grant_json`
	managedRunColumnsM = `m.workspace_id, m.run_id, m.domain, m.cluster_id, m.state, m.lease_owner, m.lease_until,
          m.writer_epoch, m.sandbox_id, m.sandbox_incarnation, m.acp_session_id, m.shim_pid, m.cursor_seq,
          m.dag_checkpoint, m.spec_json, m.result_json, m.error_message,
          m.active_elapsed_ms, m.suspended_at, m.wait_expires_at, m.wait_revision, m.created_at, m.updated_at, m.wait_kind, m.pending_approval_json, m.approval_grant_json`
)

func scanRun(row pgx.Row) (RunRecord, error) {
	var rec RunRecord
	var domain, state, waitKind string
	var epoch, incarnation, shimPID, cursor, waitRev int64
	var dagRaw, specRaw, resRaw, pendingApprovalRaw, grantRaw []byte
	err := row.Scan(
		&rec.WorkspaceID, &rec.RunID, &domain, &rec.ClusterID, &state, &rec.LeaseOwner, &rec.LeaseUntil,
		&epoch, &rec.SandboxID, &incarnation, &rec.ACPSessionID, &shimPID, &cursor,
		&dagRaw, &specRaw, &resRaw, &rec.ErrorMessage,
		&rec.ActiveElapsedMs, &rec.SuspendedAt, &rec.WaitExpiresAt, &waitRev, &rec.CreatedAt, &rec.UpdatedAt,
		&waitKind, &pendingApprovalRaw, &grantRaw,
	)
	if err != nil {
		return RunRecord{}, err
	}
	rec.Domain = Domain(domain)
	rec.State = RunState(state)
	rec.WaitKind = WaitKind(waitKind)
	rec.WriterEpoch = nonNegativeUint64(epoch)
	rec.WaitRevision = nonNegativeUint64(waitRev)
	if incarnation > 0 {
		rec.SandboxIncarnation = int(incarnation)
	}
	rec.ShimPID = nonNegativeUint32(shimPID)
	rec.CursorSeq = nonNegativeUint64(cursor)
	if len(grantRaw) != 0 {
		if err := json.Unmarshal(grantRaw, &rec.approvalGrant); err != nil {
			return RunRecord{}, fmt.Errorf("decode managed run approval_grant_json: %w", err)
		}
	}
	if err := decodeRunJSONColumns(&rec, dagRaw, specRaw, resRaw, pendingApprovalRaw); err != nil {
		return RunRecord{}, err
	}
	return rec, nil
}

func decodeRunJSONColumns(rec *RunRecord, dagRaw, specRaw, resRaw, pendingApprovalRaw []byte) error {
	if len(dagRaw) > 0 {
		if err := json.Unmarshal(dagRaw, &rec.DAGCheckpoint); err != nil {
			return fmt.Errorf("decode managed run dag_checkpoint: %w", err)
		}
	}
	if len(specRaw) > 0 {
		if err := json.Unmarshal(specRaw, &rec.Spec); err != nil {
			return fmt.Errorf("decode managed run spec_json: %w", err)
		}
	}
	if len(resRaw) > 0 {
		if err := json.Unmarshal(resRaw, &rec.Result); err != nil {
			return fmt.Errorf("decode managed run result_json: %w", err)
		}
	}
	if req, err := decodePendingApprovalJSON(pendingApprovalRaw); err != nil {
		return err
	} else if req != nil {
		rec.PendingApproval = req
	}
	return nil
}

func decodePendingApprovalJSON(raw []byte) (*ToolApprovalRequest, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil, nil
	}
	var req ToolApprovalRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("decode managed run pending_approval_json: %w", err)
	}
	if req.ApprovalID == "" {
		return nil, nil
	}
	return &req, nil
}

func checkedEpoch(epoch uint64) (int64, error) {
	if epoch > 1<<62 {
		return 0, fmt.Errorf("%w: epoch overflow", ErrInvalidSpec)
	}
	return int64(epoch), nil
}

func safeInt64(v uint64) int64 {
	if v > 1<<62 {
		return 1 << 62
	}
	return int64(v)
}

func nonNegativeUint64(v int64) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v)
}

func nonNegativeUint32(v int64) uint32 {
	if v <= 0 || v > 0xffffffff {
		return 0
	}
	return uint32(v)
}

// CompleteInvocationByChildTask marks the invocation terminal and re-queues waiting parent runs
// only once no other sibling invocation remains pending.
func (s *PostgresStore) CompleteInvocationByChildTask(ctx context.Context, childTaskID string, state InvocationState, resultJSON []byte) (InvocationRecord, bool, error) {
	if !terminalInvocationState(state) {
		return InvocationRecord{}, false, ErrInvalidSpec
	}
	switch query := s.query.(type) {
	case *pgxpool.Pool:
		tx, err := query.Begin(ctx)
		if err != nil {
			return InvocationRecord{}, false, err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		inv, woke, err := completeChildTaskInTransaction(ctx, tx, childTaskID, state, resultJSON)
		if err != nil {
			return InvocationRecord{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return InvocationRecord{}, false, err
		}
		return inv, woke, nil
	case pgx.Tx:
		return completeChildTaskInTransaction(ctx, query, childTaskID, state, resultJSON)
	default:
		return s.completeChildTask(ctx, childTaskID, state, resultJSON, "", "")
	}
}

func completeChildTaskInTransaction(ctx context.Context, tx pgx.Tx, childTaskID string, state InvocationState, resultJSON []byte) (InvocationRecord, bool, error) {
	const lock = `
SELECT p.workspace_id, p.run_id
FROM managed_runs p
JOIN managed_run_invocations i ON i.workspace_id = p.workspace_id AND i.parent_run_id = p.run_id
WHERE i.child_task_id = $1
  AND (SELECT count(*) FROM managed_run_invocations WHERE child_task_id = $1) = 1
FOR UPDATE OF p`
	var workspaceID, runID string
	err := tx.QueryRow(ctx, lock, childTaskID).Scan(&workspaceID, &runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvocationRecord{}, false, ErrInvocationNotFound
	}
	if err != nil {
		return InvocationRecord{}, false, err
	}
	store := PostgresStore{query: tx}
	return store.completeChildTask(ctx, childTaskID, state, resultJSON, workspaceID, runID)
}

const completeChildInvocationSQL = `
WITH updated_inv AS (
    UPDATE managed_run_invocations
    SET state = $1, result_json = $2, updated_at = NOW()
    WHERE child_task_id = $3 AND state = 'pending'
      AND ($4 = '' OR (workspace_id = $4 AND parent_run_id = $5))
    RETURNING workspace_id, parent_run_id, node_id, attempt, idempotency_key, child_task_id, state, result_json, created_at, updated_at
), wake_parent AS (
    UPDATE managed_runs m
    SET state = 'queued', wait_kind = '', suspended_at = NULL, wait_expires_at = NULL, updated_at = NOW()
    FROM updated_inv u
    WHERE m.workspace_id = u.workspace_id
      AND m.run_id = u.parent_run_id
      AND m.state = 'waiting'
      AND CASE WHEN m.result_json#>>'{childWait,revision}' = m.wait_revision::text THEN
          m.wait_kind = 'child_task'
          AND m.result_json#>>'{childWait,nodeId}' = u.node_id
          AND m.result_json#>>'{childWait,attempt}' = GREATEST(u.attempt, 1)::text
          AND m.result_json#>>'{childWait,idempotencyKey}' = u.idempotency_key
          AND m.result_json#>>'{childWait,childTaskId}' = u.child_task_id
      ELSE
          (
              m.wait_kind = 'child_task'
              OR (m.wait_kind = '' AND (
                  m.wait_revision = 0
                  OR (m.result_json->'nodes'->u.node_id->'externalWait'->>'taskId' = u.child_task_id
                      AND NOT jsonb_path_exists(m.result_json, '$.nodes.* ? (@.state == "waiting" && (!exists(@.waitingForChildTasks) || @.waitingForChildTasks != true))'))
              ))
          )
          AND COALESCE((m.result_json->'nodeAttempts'->>u.node_id)::int, GREATEST(u.attempt, 1)) = GREATEST(u.attempt, 1)
          AND (
              NOT jsonb_path_exists(m.result_json, '$.nodes.* ? (@.waitingForChildTasks == true)')
              OR (m.result_json->'nodes'->u.node_id->>'waitingForChildTasks' = 'true'
                  AND COALESCE(m.result_json->'nodes'->u.node_id->'externalWait'->>'taskId', u.child_task_id) = u.child_task_id)
          )
          AND NOT EXISTS (
              SELECT 1
              FROM managed_run_invocations p
              WHERE p.workspace_id = u.workspace_id
                AND p.parent_run_id = u.parent_run_id
                AND p.child_task_id <> $3
                AND p.state = 'pending'
          )
      END
    RETURNING m.run_id
)
SELECT u.workspace_id, u.parent_run_id, u.node_id, u.attempt, u.idempotency_key, u.child_task_id,
       u.state, u.result_json, u.created_at, u.updated_at,
       EXISTS(SELECT 1 FROM wake_parent) AS woke
FROM updated_inv u`

func (s *PostgresStore) completeChildTask(ctx context.Context, childTaskID string, state InvocationState, resultJSON []byte, workspaceID, runID string) (InvocationRecord, bool, error) {
	if len(resultJSON) == 0 {
		resultJSON = []byte("{}")
	}

	var out InvocationRecord
	var gotState string
	var woke bool
	err := s.query.QueryRow(ctx, completeChildInvocationSQL, string(state), resultJSON, childTaskID, workspaceID, runID).Scan(
		&out.WorkspaceID, &out.ParentRunID, &out.NodeID, &out.Attempt, &out.IdempotencyKey,
		&out.ChildTaskID, &gotState, &out.ResultJSON, &out.CreatedAt, &out.UpdatedAt, &woke,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		existing, readErr := s.getInvocationByChildTask(ctx, childTaskID, workspaceID, runID)
		return existing, false, readErr
	}
	if err != nil {
		return InvocationRecord{}, false, err
	}
	out.State = InvocationState(gotState)
	return out, woke, nil
}

func (s *PostgresStore) getInvocationByChildTask(ctx context.Context, childTaskID, workspaceID, runID string) (InvocationRecord, error) {
	const sql = `
SELECT workspace_id, parent_run_id, node_id, attempt, idempotency_key, child_task_id, state, result_json, created_at, updated_at
FROM managed_run_invocations WHERE child_task_id = $1
  AND ($2 = '' OR (workspace_id = $2 AND parent_run_id = $3))`
	var inv InvocationRecord
	var state string
	err := s.query.QueryRow(ctx, sql, childTaskID, workspaceID, runID).Scan(&inv.WorkspaceID, &inv.ParentRunID, &inv.NodeID, &inv.Attempt,
		&inv.IdempotencyKey, &inv.ChildTaskID, &state, &inv.ResultJSON, &inv.CreatedAt, &inv.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvocationRecord{}, ErrInvocationNotFound
	}
	inv.State = InvocationState(state)
	return inv, err
}
