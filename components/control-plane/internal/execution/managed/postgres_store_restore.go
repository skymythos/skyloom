package managed

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// BindRestoredSandbox attaches a restored E2B sandbox ID and updates durable generation fields.
func (s *PostgresStore) BindRestoredSandbox(
	ctx context.Context,
	workspaceID, runID, sandboxID string,
	runtimeGeneration int,
	executionGeneration uint64,
) (RunRecord, error) {
	trimmedSandbox := strings.TrimSpace(sandboxID)
	rtGen := max(runtimeGeneration, 1)
	execGen := max(executionGeneration, 1)
	const sql = `
UPDATE managed_runs
SET sandbox_id = CASE WHEN $1::text <> '' THEN $1::text ELSE sandbox_id END,
    sandbox_incarnation = GREATEST(sandbox_incarnation + 1, $2::integer),
    acp_session_id = '',
    shim_pid = 0,
    result_json = (COALESCE(result_json, '{}'::jsonb) - 'nodeSessions') || jsonb_build_object(
        'runtimeGeneration', $2::integer,
        'executionGeneration', GREATEST(COALESCE((result_json->>'executionGeneration')::bigint, 1), $3::bigint)
    ),
    updated_at = NOW()
WHERE workspace_id = $4::text AND run_id = $5::text AND state NOT IN ('queued', 'running')
  AND NOT EXISTS (SELECT 1 FROM managed_sandbox_retirements retired
     WHERE retired.cluster_id=managed_runs.cluster_id AND retired.sandbox_id=$1)
RETURNING ` + managedRunColumns
	rec, err := scanRun(s.query.QueryRow(ctx, sql, trimmedSandbox, rtGen, safeInt64(execGen), workspaceID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		existing, getErr := s.GetRun(ctx, workspaceID, runID)
		if getErr != nil {
			return RunRecord{}, getErr
		}
		if existing.State == StateQueued || existing.State == StateRunning {
			return RunRecord{}, ErrRunBusy
		}
		return RunRecord{}, ErrLeaseLost
	}
	return rec, err
}

// ResumeStageRun persists downstream resets, next attempts, checkpoint receipt, and re-queues the run.
func (s *PostgresStore) ResumeStageRun(ctx context.Context, workspaceID, runID string, update StageResumeUpdate) (RunRecord, error) {
	rec, err := s.GetRun(ctx, workspaceID, runID)
	if err != nil {
		return RunRecord{}, err
	}
	if resolved, done, err := classifyResumeRunState(rec, update.Receipt.CommandID); done || err != nil {
		return resolved, err
	}
	epochI64, err := checkedEpoch(rec.WriterEpoch)
	if err != nil {
		return RunRecord{}, err
	}
	applyStageResumeState(&rec, update, time.Now().UTC())
	dagJSON, resJSON, err := marshalResumeRunJSON(rec)
	if err != nil {
		return RunRecord{}, err
	}
	const sql = `
UPDATE managed_runs
SET state = 'queued',
    lease_owner = '',
    lease_until = NULL,
    suspended_at = NULL,
    wait_expires_at = NULL,
    error_message = '',
    sandbox_id = $1::text,
    sandbox_incarnation = $2::integer,
    acp_session_id = '',
    shim_pid = 0,
    dag_checkpoint = $3::jsonb,
    result_json = $4::jsonb,
    updated_at = NOW()
WHERE workspace_id = $5::text AND run_id = $6::text AND writer_epoch = $7::bigint AND state NOT IN ('queued', 'running')
  AND NOT EXISTS (SELECT 1 FROM managed_sandbox_retirements retired
     WHERE retired.cluster_id=managed_runs.cluster_id AND retired.sandbox_id=$1)
RETURNING ` + managedRunColumns
	updated, err := scanRun(s.query.QueryRow(ctx, sql,
		rec.SandboxID, rec.SandboxIncarnation, dagJSON, resJSON, workspaceID, runID, epochI64,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return s.resolveResumeStageConflict(ctx, workspaceID, runID, update.Receipt.CommandID)
	}
	return updated, err
}

func classifyResumeRunState(rec RunRecord, commandID string) (RunRecord, bool, error) {
	if _, exists := rec.Result.ResumeReceipts[commandID]; exists {
		return rec, true, nil
	}
	if rec.State == StateQueued || rec.State == StateRunning {
		return RunRecord{}, false, ErrRunBusy
	}
	return RunRecord{}, false, nil
}

func marshalResumeRunJSON(rec RunRecord) ([]byte, []byte, error) {
	dagJSON, err := json.Marshal(rec.DAGCheckpoint)
	if err != nil {
		return nil, nil, err
	}
	resJSON, err := json.Marshal(rec.Result)
	if err != nil {
		return nil, nil, err
	}
	return dagJSON, resJSON, nil
}

func (s *PostgresStore) resolveResumeStageConflict(ctx context.Context, workspaceID, runID, commandID string) (RunRecord, error) {
	current, err := s.GetRun(ctx, workspaceID, runID)
	if err != nil {
		return RunRecord{}, err
	}
	if _, exists := current.Result.ResumeReceipts[commandID]; exists {
		return current, nil
	}
	if current.State == StateQueued || current.State == StateRunning {
		return RunRecord{}, ErrRunBusy
	}
	return RunRecord{}, ErrLeaseLost
}
