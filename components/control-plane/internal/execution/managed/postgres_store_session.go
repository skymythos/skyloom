package managed

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

func marshalPendingApprovalJSON(req *ToolApprovalRequest) ([]byte, error) {
	if req == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(req)
}

// ParkSessionIdleWarm parks a completed DomainSession turn into waiting(idle_warm) under writer_epoch CAS.
func (s *PostgresStore) ParkSessionIdleWarm(
	ctx context.Context,
	workspaceID, runID string,
	epoch uint64,
	params SuspendParams,
) error {
	epochI64, err := checkedEpoch(epoch)
	if err != nil {
		return err
	}
	res := params.Result
	res.PendingInput = ""
	res.PendingInputFiles = nil
	res.TurnCount++
	resJSON, err := json.Marshal(res)
	if err != nil {
		return err
	}
	const sql = `
UPDATE managed_runs
SET state = 'waiting',
    approval_grant_json = NULL,
    wait_kind = 'idle_warm',
    pending_approval_json = '{}'::jsonb,
    sandbox_id = $1,
    dag_checkpoint = '{}'::jsonb,
    result_json = $2::jsonb,
    active_elapsed_ms = active_elapsed_ms + $3,
    suspended_at = $4,
    wait_expires_at = $5,
    wait_revision = wait_revision + 1,
    lease_until = NULL,
    updated_at = NOW()
WHERE workspace_id = $6 AND run_id = $7 AND writer_epoch = $8 AND state = 'running' AND lease_until > clock_timestamp()
  AND COALESCE((result_json->>'dagRevision')::bigint, 0) = COALESCE(($2::jsonb->>'dagRevision')::bigint, 0)`
	tag, err := s.query.Exec(ctx, sql,
		params.SandboxID, resJSON, max(params.ElapsedDeltaMs, 0),
		params.SuspendedAt.UTC(), params.WaitExpiresAt.UTC(),
		workspaceID, runID, epochI64,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// DemoteExpiredIdleWarm selects expired waiting(idle_warm) sessions via FOR UPDATE SKIP LOCKED.
func (s *PostgresStore) DemoteExpiredIdleWarm(ctx context.Context, now time.Time, limit int) ([]RunRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	const sql = `
SELECT ` + managedRunColumns + `
FROM managed_runs
WHERE state = 'waiting'
  AND wait_kind = 'idle_warm'
  AND wait_expires_at IS NOT NULL
  AND wait_expires_at <= $1
ORDER BY wait_expires_at ASC
LIMIT $2
FOR UPDATE SKIP LOCKED`
	rows, err := s.query.Query(ctx, sql, now.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var due []RunRecord
	for rows.Next() {
		rec, scanErr := scanRun(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		due = append(due, rec)
	}
	return due, rows.Err()
}

func (s *PostgresStore) deferWarmSnapshotRetry(ctx context.Context, expected RunRecord, retryAt time.Time) (bool, error) {
	if !canDeferWarmSnapshotRetry(expected, retryAt) {
		return false, nil
	}
	const sql = `
UPDATE managed_runs
SET wait_expires_at = $1, wait_revision = wait_revision + 1, updated_at = NOW()
WHERE workspace_id = $2 AND run_id = $3 AND state = 'waiting' AND wait_kind = 'idle_warm'
  AND wait_revision = $4 AND writer_epoch = $5 AND sandbox_id = $6
  AND sandbox_incarnation = $7 AND cluster_id = $8 AND wait_expires_at = $9
  AND wait_expires_at < $1`
	tag, err := s.query.Exec(ctx, sql, retryAt.UTC(), expected.WorkspaceID, expected.RunID, expected.WaitRevision,
		expected.WriterEpoch, expected.SandboxID, expected.SandboxIncarnation, expected.ClusterID, expected.WaitExpiresAt.UTC())
	return tag.RowsAffected() == 1, err
}

// MarkSessionIdleCold transitions an idle_warm session into sandboxless idle_cold under wait_revision CAS.
func (s *PostgresStore) MarkSessionIdleCold(ctx context.Context, expected RunRecord) (RunRecord, bool, error) {
	workspaceID, runID, result := expected.WorkspaceID, expected.RunID, expected.Result
	waitRevI64, err := checkedEpoch(expected.WaitRevision)
	if err != nil {
		return RunRecord{}, false, err
	}
	result.NodeSessions = nil
	resJSON, err := json.Marshal(result)
	if err != nil {
		return RunRecord{}, false, err
	}
	const sql = `
WITH demoted AS (UPDATE managed_runs
SET sandbox_id = '',
    acp_session_id = '',
    shim_pid = 0,
    wait_kind = 'idle_cold',
    wait_expires_at = NULL,
    wait_revision = wait_revision + 1,
    result_json = $1::jsonb - 'nodeSessions',
    updated_at = NOW()
WHERE workspace_id = $2
  AND run_id = $3
  AND state = 'waiting'
  AND wait_kind = 'idle_warm'
  AND wait_revision = $4 AND writer_epoch = $5 AND sandbox_id = $6 AND sandbox_incarnation = $7
RETURNING *), retired AS (
    INSERT INTO managed_sandbox_retirements(cluster_id,sandbox_id,workspace_id,run_id,sandbox_incarnation,writer_epoch)
    SELECT cluster_id,$6,workspace_id,run_id,sandbox_incarnation,writer_epoch FROM demoted WHERE $6<>''
)
SELECT ` + managedRunColumns + ` FROM demoted`
	rec, err := scanRun(s.query.QueryRow(ctx, sql, resJSON, workspaceID, runID, waitRevI64, expected.WriterEpoch, expected.SandboxID, expected.SandboxIncarnation))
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

func (s *PostgresStore) AppendSessionTurn(ctx context.Context, workspaceID, runID, input string) (RunRecord, error) {
	return s.AppendSessionTurnWithFiles(ctx, workspaceID, runID, input, nil)
}

func (s *PostgresStore) AppendSessionTurnWithFiles(ctx context.Context, workspaceID, runID, input string, files []WorkspaceInputFileRef) (RunRecord, error) {
	filesJSON, err := json.Marshal(files)
	if err != nil {
		return RunRecord{}, err
	}
	if len(files) == 0 {
		filesJSON = []byte("[]")
	}
	const sql = `
UPDATE managed_runs
SET state = 'queued',
    wait_kind = '',
    pending_approval_json = '{}'::jsonb,
    lease_owner = '',
    lease_until = NULL,
    suspended_at = NULL,
    wait_expires_at = NULL,
    wait_revision = wait_revision + 1,
    dag_checkpoint = '{}'::jsonb,
    result_json = COALESCE(result_json, '{}'::jsonb) || jsonb_build_object('pendingInput', $1::text, 'pendingInputFiles', $2::jsonb),
    updated_at = NOW()
WHERE workspace_id = $3
  AND run_id = $4
  AND domain = 'session'
  AND state = 'waiting'
  AND wait_kind IN ('idle_warm', 'idle_cold')
RETURNING ` + managedRunColumns
	rec, err := scanRun(s.query.QueryRow(ctx, sql, input, filesJSON, workspaceID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		existing, getErr := s.GetRun(ctx, workspaceID, runID)
		if getErr != nil {
			return RunRecord{}, getErr
		}
		return RunRecord{}, classifySessionTurnError(existing)
	}
	if err != nil {
		return RunRecord{}, err
	}
	return rec, nil
}

// ResolveToolApproval settles a pending WaitKindApproval under strict wait_revision and approvalID CAS.
func (s *PostgresStore) ResolveToolApproval(
	ctx context.Context,
	workspaceID, runID, approvalID string,
	expectedWaitRev uint64,
	decision ToolApprovalDecision,
) (RunRecord, bool, error) {
	waitRevI64, err := checkedEpoch(expectedWaitRev)
	if err != nil {
		return RunRecord{}, false, err
	}
	previous, err := s.GetRun(ctx, workspaceID, runID)
	if err != nil {
		return RunRecord{}, false, err
	}
	if approvalID == "" || previous.WaitRevision != expectedWaitRev || previous.PendingApproval == nil || previous.PendingApproval.ApprovalID != approvalID {
		return previous, false, ErrApprovalConflict
	}
	grant, err := newToolApprovalGrant(previous, decision.Approved)
	if err != nil {
		return RunRecord{}, false, err
	}
	grantJSON, err := grant.jsonValue()
	if err != nil {
		return RunRecord{}, false, err
	}
	resolved := normalizeApprovalDecision(approvalID, decision, time.Now().UTC())
	decJSON, err := json.Marshal(resolved)
	if err != nil {
		return RunRecord{}, false, err
	}
	pendingInput := formatApprovalResumeInput(resolved)
	const sql = `
UPDATE managed_runs
SET state = 'queued',
    wait_kind = '',
    pending_approval_json = '{}'::jsonb,
    lease_owner = '',
    lease_until = NULL,
    suspended_at = NULL,
    wait_expires_at = NULL,
    wait_revision = wait_revision + 1,
    approval_grant_json = $7::jsonb,
    result_json = COALESCE(result_json, '{}'::jsonb)
        || jsonb_build_object(
            'lastApprovalDecision',
            $1::jsonb || jsonb_build_object('toolName', pending_approval_json->>'toolName'),
            'pendingInput',
            $2::text
        ),
    updated_at = NOW()
WHERE workspace_id = $3
  AND run_id = $4
  AND state = 'waiting'
  AND wait_kind = 'approval'
  AND (wait_expires_at IS NULL OR wait_expires_at = TIMESTAMPTZ '0001-01-01 00:00:00+00' OR wait_expires_at > clock_timestamp())
  AND wait_revision = $5
  AND pending_approval_json->>'approvalId' = $6
  AND writer_epoch = $8
RETURNING ` + managedRunColumns
	rec, err := scanRun(s.query.QueryRow(ctx, sql, decJSON, pendingInput, workspaceID, runID, waitRevI64, approvalID, grantJSON, previous.WriterEpoch))
	if errors.Is(err, pgx.ErrNoRows) {
		existing, getErr := s.GetRun(ctx, workspaceID, runID)
		if getErr != nil {
			return RunRecord{}, false, getErr
		}
		return existing, false, ErrApprovalConflict
	}
	if err != nil {
		return RunRecord{}, false, err
	}
	return rec, true, nil
}

func (s *PostgresStore) FailWarmSession(ctx context.Context, expected RunRecord) (bool, error) {
	const sql = `
WITH failed AS (UPDATE managed_runs
SET state='failed', error_message='idle_snapshot_failed', wait_kind='', wait_revision=wait_revision+1,
    lease_until=NULL, suspended_at=NULL, wait_expires_at=NULL, sandbox_id='', acp_session_id='', shim_pid=0,
    result_json=result_json-'nodeSessions', updated_at=NOW()
WHERE workspace_id=$1 AND run_id=$2 AND state='waiting' AND wait_kind='idle_warm'
  AND wait_revision=$3 AND writer_epoch=$4 AND sandbox_id=$5 AND sandbox_incarnation=$6
RETURNING cluster_id,workspace_id,run_id,sandbox_incarnation,writer_epoch)
INSERT INTO managed_sandbox_retirements(cluster_id,sandbox_id,workspace_id,run_id,sandbox_incarnation,writer_epoch)
SELECT cluster_id,$5,workspace_id,run_id,sandbox_incarnation,writer_epoch FROM failed WHERE $5<>''`
	tag, err := s.query.Exec(ctx, sql, expected.WorkspaceID, expected.RunID, expected.WaitRevision, expected.WriterEpoch, expected.SandboxID, expected.SandboxIncarnation)
	return tag.RowsAffected() == 1, err
}

func (s *PostgresStore) detachTerminalSandbox(ctx context.Context, rec RunRecord) (bool, error) {
	const sql = `WITH detached AS (
 UPDATE managed_runs SET sandbox_id='', acp_session_id='',shim_pid=0,updated_at=NOW()
 WHERE workspace_id=$1 AND run_id=$2 AND writer_epoch=$3 AND sandbox_id=$4 AND sandbox_incarnation=$5
   AND state IN ('completed','failed','canceled') AND COALESCE((result_json->>'reconciliationRequired')::boolean,false)=false
   AND COALESCE((spec_json->>'retainSandboxOnExit')::boolean,false)=false
 RETURNING cluster_id,workspace_id,run_id,sandbox_incarnation,writer_epoch)
 INSERT INTO managed_sandbox_retirements(cluster_id,sandbox_id,workspace_id,run_id,sandbox_incarnation,writer_epoch)
 SELECT cluster_id,$4,workspace_id,run_id,sandbox_incarnation,writer_epoch FROM detached`
	tag, err := s.query.Exec(ctx, sql, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, rec.SandboxID, rec.SandboxIncarnation)
	return tag.RowsAffected() == 1, err
}

type retiredSandbox struct{ clusterID, sandboxID string }

func (s *PostgresStore) claimRetiredSandboxes(ctx context.Context) ([]retiredSandbox, error) {
	const sql = `WITH due AS (
   SELECT cluster_id,sandbox_id FROM managed_sandbox_retirements r
   WHERE deleted_at IS NULL AND retry_at<=NOW()
    AND NOT EXISTS(SELECT 1 FROM managed_runs m WHERE m.cluster_id=r.cluster_id AND m.sandbox_id=r.sandbox_id AND m.sandbox_id<>'')
   ORDER BY retry_at,cluster_id,sandbox_id LIMIT 8 FOR UPDATE SKIP LOCKED
 )
 UPDATE managed_sandbox_retirements r SET retry_at=NOW()+INTERVAL '1 minute'
 FROM due WHERE r.cluster_id=due.cluster_id AND r.sandbox_id=due.sandbox_id
 RETURNING r.cluster_id,r.sandbox_id`
	rows, err := s.query.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []retiredSandbox
	for rows.Next() {
		var item retiredSandbox
		if err = rows.Scan(&item.clusterID, &item.sandboxID); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *PostgresStore) confirmSandboxDeletion(ctx context.Context, clusterID, sandboxID string) {
	_, _ = s.query.Exec(ctx, "UPDATE managed_sandbox_retirements SET deleted_at=NOW() WHERE cluster_id=$1 AND sandbox_id=$2 AND deleted_at IS NULL", clusterID, sandboxID)
}

func (s *PostgresStore) enqueueUnboundSandbox(ctx context.Context, rec RunRecord) error {
	const sql = `
WITH owned AS (
    SELECT * FROM managed_runs
    WHERE workspace_id=$1 AND run_id=$2 AND cluster_id=$3 AND writer_epoch=$4
      AND state='running' AND lease_until > clock_timestamp() AND sandbox_incarnation < $6
    FOR UPDATE
)
INSERT INTO managed_sandbox_retirements(cluster_id,sandbox_id,workspace_id,run_id,sandbox_incarnation,writer_epoch)
SELECT cluster_id,$5,workspace_id,run_id,$6,writer_epoch FROM owned
WHERE NOT EXISTS(SELECT 1 FROM managed_runs WHERE cluster_id=$3 AND sandbox_id=$5 AND sandbox_id<>'')
ON CONFLICT DO NOTHING`
	_, err := s.query.Exec(ctx, sql, rec.WorkspaceID, rec.RunID, rec.ClusterID, rec.WriterEpoch, rec.SandboxID, rec.SandboxIncarnation)
	return err
}

func (s *PostgresStore) retiredSandboxDeletable(ctx context.Context, clusterID, sandboxID string) bool {
	const sql = `
SELECT EXISTS(SELECT 1 FROM managed_sandbox_retirements WHERE cluster_id=$1 AND sandbox_id=$2 AND deleted_at IS NULL)
   AND NOT EXISTS(SELECT 1 FROM managed_runs WHERE cluster_id=$1 AND sandbox_id=$2 AND sandbox_id<>'')`
	var deletable bool
	return s.query.QueryRow(ctx, sql, clusterID, sandboxID).Scan(&deletable) == nil && deletable
}
