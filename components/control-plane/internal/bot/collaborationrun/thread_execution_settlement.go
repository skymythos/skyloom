package collaborationrun

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) withThreadExecution(ctx context.Context, id string, fn func(pgx.Tx, ThreadExecution) error) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		value, err := scanThreadExecution(tx.QueryRow(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE id=$1`, id))
		if err != nil {
			return err
		}
		if _, err = getRoot(ctx, tx, value.RootID, " FOR UPDATE"); err != nil {
			return err
		}
		value, err = scanThreadExecution(tx.QueryRow(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE id=$1 FOR UPDATE`, id))
		if err != nil {
			return err
		}
		return fn(tx, value)
	})
}

// MarkThreadExecution 保留取消义务；迟到的接受或网络失败不得覆盖取消或终态。
func (r *PostgresRepository) MarkThreadExecution(ctx context.Context, id string, revision int64, state ThreadExecutionState) (ThreadExecution, error) {
	if state != ThreadAccepted && state != ThreadUnknown {
		return ThreadExecution{}, ErrInvalid
	}
	var out ThreadExecution
	err := r.withThreadExecution(ctx, id, func(tx pgx.Tx, value ThreadExecution) error {
		out = value
		if value.State == ThreadTerminal || value.State == ThreadCancelRequested || value.State == state {
			return nil
		}
		if value.Revision != revision {
			return ErrConflict
		}
		var err error
		if state == ThreadAccepted {
			out, err = scanThreadExecution(tx.QueryRow(ctx, `UPDATE collaboration_thread_executions SET state=$2,accepted_at=COALESCE(accepted_at,clock_timestamp()),revision=revision+1,updated_at=clock_timestamp() WHERE id=$1 AND revision=$3 RETURNING `+threadExecutionColumns, id, state, revision))
		} else {
			out, err = scanThreadExecution(tx.QueryRow(ctx, `UPDATE collaboration_thread_executions SET state=$2,revision=revision+1,updated_at=clock_timestamp() WHERE id=$1 AND revision=$3 RETURNING `+threadExecutionColumns, id, state, revision))
		}
		return err
	})
	return out, err
}

// CompleteThreadExecution 仅接受调用方已核验的退出或未开始证明；终态与用量一起幂等落盘。
func (r *PostgresRepository) CompleteThreadExecution(ctx context.Context, id string, revision int64, status string, usage json.RawMessage) error {
	if !validThreadTerminal(status) || !json.Valid(usage) || len(usage) > 1<<20 {
		return ErrInvalid
	}
	return r.withThreadExecution(ctx, id, func(tx pgx.Tx, value ThreadExecution) error {
		if value.State == ThreadTerminal {
			return sameThreadTerminal(ctx, tx, value, status, usage)
		}
		if value.Revision != revision {
			return ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_thread_executions SET state='terminal',terminal_status=$2,raw_usage=$3,last_stage='',last_error='',failure_count=0,next_observe_at=NULL,revision=revision+1,updated_at=clock_timestamp() WHERE id=$1 AND revision=$4`, id, status, []byte(usage), revision); err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_roots SET active_count=active_count-1,revision=revision+1,updated_at=$2 WHERE id=$1`, value.RootID, now); err != nil {
			return err
		}
		return finalizeIfDrained(ctx, tx, value.RootID, now)
	})
}

func validThreadTerminal(status string) bool {
	switch status {
	case "succeeded", "failed", "canceled", "never_started", "yielded":
		return true
	default:
		return false
	}
}

func sameThreadTerminal(ctx context.Context, tx pgx.Tx, value ThreadExecution, status string, usage json.RawMessage) error {
	if value.TerminalStatus != status {
		return ErrIdempotencyConflict
	}
	var same bool
	if err := tx.QueryRow(ctx, `SELECT raw_usage=$2::jsonb FROM collaboration_thread_executions WHERE id=$1`, value.ID, []byte(usage)).Scan(&same); err != nil {
		return err
	}
	if !same {
		return ErrIdempotencyConflict
	}
	return nil
}

func (r *PostgresRepository) RecordThreadExecutionWorkBinding(ctx context.Context, id, workItemID string, executionGeneration, requirementsRevision uint64) error {
	if !validID(id) || workItemID == "" || !validThreadWorkBinding(workItemID, executionGeneration, requirementsRevision) {
		return ErrInvalid
	}
	return r.withThreadExecution(ctx, id, func(tx pgx.Tx, value ThreadExecution) error {
		if value.State == ThreadTerminal {
			return nil
		}
		if value.WorkItemID != "" {
			if value.WorkItemID == workItemID && value.ExecutionGeneration == executionGeneration && value.RequirementsRevision == requirementsRevision {
				return nil
			}
			return ErrIdempotencyConflict
		}
		_, err := tx.Exec(ctx, `UPDATE collaboration_thread_executions SET work_item_id=$2,execution_generation=$3,requirements_revision=$4,updated_at=clock_timestamp() WHERE id=$1 AND state<>'terminal' AND work_item_id=''`, id, workItemID, executionGeneration, requirementsRevision)
		return err
	})
}

func (r *PostgresRepository) RecordThreadExecutionDiagnostic(ctx context.Context, id, stage, code string, backoff time.Duration) error {
	if !validID(id) {
		return ErrInvalid
	}
	if len(stage) > 64 {
		stage = stage[:64]
	}
	if len(code) > 64 {
		code = code[:64]
	}
	if backoff > 0 {
		millis := backoff.Milliseconds()
		if millis <= 0 {
			millis = 1
		}
		_, err := r.pool.Exec(ctx, `UPDATE collaboration_thread_executions SET last_stage=$2,last_error=$3,failure_count=failure_count+1,next_observe_at=clock_timestamp()+($4 * interval '1 millisecond'),updated_at=clock_timestamp() WHERE id=$1 AND state<>'terminal'`, id, stage, code, millis)
		return err
	}
	_, err := r.pool.Exec(ctx, `UPDATE collaboration_thread_executions SET last_stage=$2,last_error=$3,failure_count=failure_count+1,next_observe_at=NULL,updated_at=clock_timestamp() WHERE id=$1 AND state<>'terminal'`, id, stage, code)
	return err
}

func requestThreadExecutionStops(ctx context.Context, tx pgx.Tx, root string) error {
	_, err := tx.Exec(ctx, `UPDATE collaboration_thread_executions SET state='cancel_requested',revision=revision+1,updated_at=clock_timestamp() WHERE root_id=$1 AND state NOT IN ('terminal','cancel_requested')`, root)
	return err
}

func (r *PostgresRepository) FindMemberRootForTurn(ctx context.Context, owner, workspace, conversation, turn string) (string, string, error) {
	var rootID, activationID string
	err := r.pool.QueryRow(ctx, `SELECT a.root_id,a.id FROM collaboration_coordinator_activations a JOIN collaboration_roots r ON r.id=a.root_id WHERE r.owner_user_id=$1 AND r.workspace_id=$2 AND r.conversation_id=$3 AND a.native_turn_id=$4 ORDER BY a.ordinal DESC LIMIT 1`, owner, workspace, conversation, turn).Scan(&rootID, &activationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return rootID, activationID, err
}

func (r *PostgresRepository) lockTwoRoots(ctx context.Context, tx pgx.Tx, a, b string) (Root, Root, error) {
	if a == "" || a == b {
		first, err := getRoot(ctx, tx, b, " FOR UPDATE")
		return first, first, err
	}
	ids := []string{a, b}
	sort.Strings(ids)
	first, err := getRoot(ctx, tx, ids[0], " FOR UPDATE")
	if err != nil {
		return Root{}, Root{}, err
	}
	second, err := getRoot(ctx, tx, ids[1], " FOR UPDATE")
	if err != nil {
		return Root{}, Root{}, err
	}
	if ids[0] == a {
		return first, second, nil
	}
	return second, first, nil
}

func validateWaitScopeTx(ctx context.Context, tx pgx.Tx, in SettleYieldedThreadInput) error {
	var activationOK bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM collaboration_coordinator_activations WHERE root_id=$1 AND native_turn_id=$2)`, in.MemberRootID, in.TurnID).Scan(&activationOK); err != nil {
		return err
	}
	if !activationOK {
		return ErrExecutionUnverifiable
	}
	for _, invID := range in.InvocationIDs {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM collaboration_delegations WHERE root_id=$1 AND id=$2)`, in.MemberRootID, invID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrExecutionUnverifiable
		}
	}
	return nil
}

func upsertYieldWaitTx(ctx context.Context, tx pgx.Tx, in SettleYieldedThreadInput, state ThreadMemberWaitState, now time.Time) error {
	var existingWaitID string
	err := tx.QueryRow(ctx, `SELECT wait_id FROM collaboration_thread_member_waits WHERE wait_id=$1 FOR UPDATE`, in.WaitID).Scan(&existingWaitID)
	if err == nil {
		if state == MemberWaitCancelled {
			_, err = tx.Exec(ctx, `UPDATE collaboration_thread_member_waits SET parent_root_id=CASE WHEN parent_root_id='' THEN $2 ELSE parent_root_id END,thread_execution_id=CASE WHEN thread_execution_id='' THEN $3 ELSE thread_execution_id END,state='cancelled',last_error='root_stopped',updated_at=$4 WHERE wait_id=$1 AND state IN ('waiting','resuming')`, in.WaitID, in.ParentRootIDVal, in.ThreadExecutionID, now)
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_thread_member_waits SET parent_root_id=CASE WHEN parent_root_id='' THEN $2 ELSE parent_root_id END,thread_execution_id=CASE WHEN thread_execution_id='' THEN $3 ELSE thread_execution_id END,updated_at=$4 WHERE wait_id=$1`, in.WaitID, in.ParentRootIDVal, in.ThreadExecutionID, now)
		return err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	round, noProg, deadline, err := nextWaitLineageTx(ctx, tx, in, now)
	if err != nil {
		return err
	}
	invRaw, err := json.Marshal(in.InvocationIDs)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO collaboration_thread_member_waits(wait_id,parent_root_id,thread_execution_id,member_root_id,activation_id,owner_user_id,workspace_id,parent_conversation_id,conversation_id,source_turn_id,turn_id,work_item_id,execution_generation,requirements_revision,wait_round,no_progress_wakes,invocation_ids,state,deadline_at,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$20)`,
		in.WaitID, in.ParentRootIDVal, in.ThreadExecutionID, in.MemberRootID, in.ActivationID, in.OwnerUserID, in.WorkspaceID, in.ParentConversationID, in.ConversationID, in.SourceTurnID, in.TurnID, in.WorkItemID, in.ExecutionGeneration, in.RequirementsRevision, round, noProg, invRaw, string(state), deadline, now)
	return err
}

func nextWaitLineageTx(ctx context.Context, tx pgx.Tx, in SettleYieldedThreadInput, now time.Time) (int, int, time.Time, error) {
	round, noProg, deadline := 1, 0, now.Add(DefaultMemberWaitTTL)
	if !in.DeadlineAt.IsZero() && in.DeadlineAt.Before(deadline) {
		deadline = in.DeadlineAt
	}
	var prevRound, prevNoProg int
	var prevDeadline time.Time
	err := tx.QueryRow(ctx, `SELECT wait_round,no_progress_wakes,deadline_at FROM collaboration_thread_member_waits WHERE member_root_id=$1 ORDER BY created_at DESC LIMIT 1`, in.MemberRootID).Scan(&prevRound, &prevNoProg, &prevDeadline)
	if errors.Is(err, pgx.ErrNoRows) {
		return round, noProg, deadline, nil
	}
	if err != nil {
		return 0, 0, time.Time{}, err
	}
	return prevRound + 1, prevNoProg, prevDeadline, nil
}

func (r *PostgresRepository) SettleYieldedThreadExecution(ctx context.Context, in SettleYieldedThreadInput) error {
	if !validSettleYieldInput(in) {
		return ErrInvalid
	}
	return r.withTx(ctx, func(tx pgx.Tx) error {
		return r.settleYieldedTx(ctx, tx, in)
	})
}

func validSettleYieldInput(in SettleYieldedThreadInput) bool {
	return validID(in.WaitID) && validID(in.ThreadExecutionID) && validID(in.MemberRootID) &&
		len(in.InvocationIDs) > 0 && json.Valid(in.Usage) &&
		validThreadWorkBinding(in.WorkItemID, in.ExecutionGeneration, in.RequirementsRevision)
}

func (r *PostgresRepository) settleYieldedTx(ctx context.Context, tx pgx.Tx, in SettleYieldedThreadInput) error {
	value, err := scanThreadExecution(tx.QueryRow(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE id=$1`, in.ThreadExecutionID))
	if err != nil {
		return err
	}
	parentRoot, memberRoot, err := r.lockTwoRoots(ctx, tx, value.RootID, in.MemberRootID)
	if err != nil {
		return err
	}
	value, err = scanThreadExecution(tx.QueryRow(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE id=$1 FOR UPDATE`, in.ThreadExecutionID))
	if err != nil {
		return err
	}
	if value.State == ThreadTerminal {
		return sameThreadTerminal(ctx, tx, value, "yielded", in.Usage)
	}
	if value.Revision != in.ExpectedRevision {
		return ErrConflict
	}
	return r.commitYieldedExecutionTx(ctx, tx, value, parentRoot, memberRoot, in)
}

func (r *PostgresRepository) commitYieldedExecutionTx(ctx context.Context, tx pgx.Tx, value ThreadExecution, parentRoot, memberRoot Root, in SettleYieldedThreadInput) error {
	if err := validateWaitScopeTx(ctx, tx, in); err != nil {
		return err
	}
	now, err := r.txNow(ctx, tx)
	if err != nil {
		return err
	}
	in.ParentRootIDVal = value.RootID
	waitState := initialYieldWaitState(memberRoot, parentRoot, true)
	if err = upsertYieldWaitTx(ctx, tx, in, waitState, now); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE collaboration_thread_executions SET state='terminal',terminal_status='yielded',raw_usage=$2,last_stage='',last_error='',failure_count=0,next_observe_at=NULL,revision=revision+1,updated_at=$3 WHERE id=$1 AND revision=$4`, value.ID, []byte(in.Usage), now, in.ExpectedRevision); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE collaboration_roots SET active_count=active_count-1,revision=revision+1,updated_at=$2 WHERE id=$1`, value.RootID, now); err != nil {
		return err
	}
	return finalizeIfDrained(ctx, tx, value.RootID, now)
}

func (r *PostgresRepository) EnsureMemberRootYieldWait(ctx context.Context, in SettleYieldedThreadInput) error {
	if !validEnsureYieldInput(in) {
		return ErrInvalid
	}
	return r.withTx(ctx, func(tx pgx.Tx) error {
		if err := fillYieldParentExecutionTx(ctx, tx, &in); err != nil {
			return err
		}
		parentRoot, memberRoot, err := r.lockTwoRoots(ctx, tx, in.ParentRootIDVal, in.MemberRootID)
		if err != nil {
			return err
		}
		if err = validateWaitScopeTx(ctx, tx, in); err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		return upsertYieldWaitTx(ctx, tx, in, initialYieldWaitState(memberRoot, parentRoot, in.ParentRootIDVal != ""), now)
	})
}

func validEnsureYieldInput(in SettleYieldedThreadInput) bool {
	return validID(in.WaitID) && validID(in.MemberRootID) && len(in.InvocationIDs) > 0 &&
		validThreadWorkBinding(in.WorkItemID, in.ExecutionGeneration, in.RequirementsRevision)
}

func initialYieldWaitState(memberRoot, parentRoot Root, hasParent bool) ThreadMemberWaitState {
	if memberRoot.State != RootActive || (hasParent && parentRoot.State != RootActive) {
		return MemberWaitCancelled
	}
	return MemberWaitWaiting
}

func (r *PostgresRepository) HasOpenThreadMemberWaits(ctx context.Context, rootID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM collaboration_thread_member_waits WHERE (parent_root_id=$1 OR member_root_id=$1) AND state IN ('waiting','resuming'))`, rootID).Scan(&exists)
	return exists, err
}

func (r *PostgresRepository) OpenMemberRootWait(ctx context.Context, memberRootID string) (ThreadMemberWait, error) {
	return scanThreadMemberWait(r.pool.QueryRow(ctx, `SELECT `+threadMemberWaitColumns+` FROM collaboration_thread_member_waits WHERE member_root_id=$1 AND state IN ('waiting','resuming') ORDER BY created_at DESC LIMIT 1`, memberRootID))
}

func (r *PostgresRepository) WaitByContinuation(ctx context.Context, continuationID string) (ThreadMemberWait, error) {
	return scanThreadMemberWait(r.pool.QueryRow(ctx, `SELECT `+threadMemberWaitColumns+` FROM collaboration_thread_member_waits WHERE continuation_id=$1 LIMIT 1`, continuationID))
}

func (r *PostgresRepository) WaitResumePending(ctx context.Context, threadExecutionID string) (bool, error) {
	var pending bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM collaboration_thread_member_waits WHERE resume_execution_id=$1 AND state='resuming')`, threadExecutionID).Scan(&pending)
	return pending, err
}

func (r *PostgresRepository) BindThreadWaitResumeExecution(ctx context.Context, waitID, continuationID, execID, turnID string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE collaboration_thread_member_waits SET resume_execution_id=$3,resume_turn_id=$4,updated_at=clock_timestamp() WHERE wait_id=$1 AND continuation_id=$2 AND state='resuming'`, waitID, continuationID, execID, turnID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_thread_wait_wakes SET resume_turn_id=$2,updated_at=clock_timestamp() WHERE wait_id=$1 AND continuation_id=$3`, waitID, turnID, continuationID)
		return err
	})
}

func (r *PostgresRepository) ConfirmThreadWaitResumed(ctx context.Context, continuationID, turnID string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		w, err := scanThreadMemberWait(tx.QueryRow(ctx, `SELECT `+threadMemberWaitColumns+` FROM collaboration_thread_member_waits WHERE continuation_id=$1`, continuationID))
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_thread_member_waits SET state='resumed',resume_turn_id=$2,updated_at=clock_timestamp() WHERE wait_id=$1 AND state IN ('waiting','resuming')`, w.WaitID, turnID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_thread_wait_wakes SET state='resumed',resume_turn_id=$2,updated_at=clock_timestamp() WHERE wait_id=$1 AND continuation_id=$3`, w.WaitID, turnID, continuationID)
		return err
	})
}

func (r *PostgresRepository) CancelThreadWaitByID(ctx context.Context, waitID, reason string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		w, err := scanThreadMemberWait(tx.QueryRow(ctx, `SELECT `+threadMemberWaitColumns+` FROM collaboration_thread_member_waits WHERE wait_id=$1`, waitID))
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, _, err = r.lockTwoRoots(ctx, tx, w.ParentRootID, w.MemberRootID); err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_thread_wait_wakes SET state='cancelled',updated_at=$2 WHERE wait_id=$1 AND state='resuming'`, w.WaitID, now); err != nil {
			return err
		}
		return cancelWaitLockedTx(ctx, tx, w, reason, now)
	})
}

func (r *PostgresRepository) CancelThreadWaitByResumeExecution(ctx context.Context, execID, reason string) error {
	var waitID string
	err := r.pool.QueryRow(ctx, `SELECT wait_id FROM collaboration_thread_member_waits WHERE resume_execution_id=$1 AND state='resuming' LIMIT 1`, execID).Scan(&waitID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return r.CancelThreadWaitByID(ctx, waitID, reason)
}

func (r *PostgresRepository) OpenChildMemberRoots(ctx context.Context, parentRootID string) ([]string, error) {
	return scanIDs(ctx, r.pool, `SELECT DISTINCT member_root_id FROM collaboration_thread_member_waits WHERE parent_root_id=$1 AND member_root_id <> ''`, parentRootID)
}
