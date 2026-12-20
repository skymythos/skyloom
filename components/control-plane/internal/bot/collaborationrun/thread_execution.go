package collaborationrun

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

type ThreadExecutionState string

const (
	ThreadDispatchIntent  ThreadExecutionState = "dispatch_intent"
	ThreadAccepted        ThreadExecutionState = "accepted"
	ThreadUnknown         ThreadExecutionState = "unknown"
	ThreadCancelRequested ThreadExecutionState = "cancel_requested"
	ThreadTerminal        ThreadExecutionState = "terminal"
)

type ThreadExecution struct {
	ID, RootID, OwnerUserID, WorkspaceID            string
	ParentConversationID, SourceTurnID              string
	ConversationID, TurnID, StartKey, RequestDigest string
	Target                                          ExecutionTarget
	State                                           ThreadExecutionState
	Revision                                        int64
	TerminalStatus                                  string
	RawUsage                                        json.RawMessage
}

const threadExecutionColumns = `id,root_id,owner_user_id,workspace_id,parent_conversation_id,source_turn_id,conversation_id,turn_id,target,start_key,request_digest,state,revision,terminal_status,raw_usage`

func scanThreadExecution(row pgx.Row) (ThreadExecution, error) {
	var value ThreadExecution
	var target []byte
	err := row.Scan(&value.ID, &value.RootID, &value.OwnerUserID, &value.WorkspaceID, &value.ParentConversationID, &value.SourceTurnID, &value.ConversationID, &value.TurnID, &target, &value.StartKey, &value.RequestDigest, &value.State, &value.Revision, &value.TerminalStatus, &value.RawUsage)
	if errors.Is(err, pgx.ErrNoRows) {
		return value, ErrNotFound
	}
	if err != nil {
		return value, err
	}
	err = json.Unmarshal(target, &value.Target)
	return value, err
}

func (r *PostgresRepository) ThreadExecution(ctx context.Context, id string) (ThreadExecution, error) {
	return scanThreadExecution(r.pool.QueryRow(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE id=$1`, id))
}

func (r *PostgresRepository) ThreadSourceTarget(ctx context.Context, root, source string) (ExecutionTarget, error) {
	var raw []byte
	err := r.pool.QueryRow(ctx, `SELECT target FROM collaboration_coordinator_activations WHERE root_id=$1 AND native_turn_id=$2 ORDER BY ordinal LIMIT 1`, root, source).Scan(&raw)
	var target ExecutionTarget
	if errors.Is(err, pgx.ErrNoRows) {
		return target, ErrNotCoordinator
	}
	if err != nil {
		return target, err
	}
	err = json.Unmarshal(raw, &target)
	return target, err
}

const ThreadExecutionBatchSize = 100

func (r *PostgresRepository) PendingThreadExecutions(ctx context.Context, after string) ([]ThreadExecution, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE state <> 'terminal' AND id > $1 ORDER BY id LIMIT $2`, after, ThreadExecutionBatchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []ThreadExecution{}
	for rows.Next() {
		value, err := scanThreadExecution(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func validThreadExecution(in ThreadExecution) bool {
	for _, value := range []string{in.ID, in.RootID, in.OwnerUserID, in.WorkspaceID, in.ParentConversationID, in.SourceTurnID, in.ConversationID, in.TurnID, in.StartKey} {
		if !validID(value) {
			return false
		}
	}
	return in.ConversationID != in.ParentConversationID && sha256Pattern.MatchString(in.RequestDigest) && validID(in.Target.ID) && in.Target.Generation > 0 && (in.Target.Kind == TargetDevelopmentEnvironment || in.Target.Kind == TargetPersonalMachine)
}

// RegisterThreadExecution 先占真实执行槽再允许外部接受；重放只返回同一定位，不重占槽。
func (r *PostgresRepository) RegisterThreadExecution(ctx context.Context, in ThreadExecution) (ThreadExecution, error) {
	if !validThreadExecution(in) {
		return ThreadExecution{}, ErrInvalid
	}
	var out ThreadExecution
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if err = threadExecutionRoot(root, in); err != nil {
			return err
		}
		old, err := scanThreadExecution(tx.QueryRow(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE id=$1`, in.ID))
		if err == nil {
			if !sameThreadExecution(old, in) {
				return ErrIdempotencyConflict
			}
			out = old
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		if err = r.admitThreadExecution(ctx, tx, root, in); err != nil {
			return err
		}
		out, err = scanThreadExecution(tx.QueryRow(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE id=$1`, in.ID))
		return err
	})
	return out, err
}

func threadExecutionRoot(root Root, in ThreadExecution) error {
	if root.OwnerUserID != in.OwnerUserID || root.WorkspaceID != in.WorkspaceID || root.ConversationID != in.ParentConversationID {
		return ErrForbidden
	}
	if root.State != RootActive {
		return ErrRootNotActive
	}
	if root.AdmissionBlocked {
		return ErrAdmissionBlocked
	}
	if root.ContractVersion != ContractFusionBot {
		return ErrNotCoordinator
	}
	return nil
}

func sameThreadExecution(a, b ThreadExecution) bool {
	return a.RootID == b.RootID && a.SourceTurnID == b.SourceTurnID && a.ConversationID == b.ConversationID && a.TurnID == b.TurnID && a.Target == b.Target && a.StartKey == b.StartKey && a.RequestDigest == b.RequestDigest
}

func (r *PostgresRepository) admitThreadExecution(ctx context.Context, tx pgx.Tx, root Root, in ThreadExecution) error {
	now, err := r.txNow(ctx, tx)
	if err != nil {
		return err
	}
	if root.deadlineExpired(now) {
		return ErrDeadlineExceeded
	}
	if root.Limits.BudgetMode != BudgetNone {
		return ErrEnforcementUnavailable
	}
	if root.ActiveCount >= root.Limits.MaxConcurrency {
		return ErrConcurrencyLimit
	}
	var target []byte
	err = tx.QueryRow(ctx, `SELECT target FROM collaboration_coordinator_activations WHERE root_id=$1 AND native_turn_id=$2 ORDER BY ordinal LIMIT 1`, root.ID, in.SourceTurnID).Scan(&target)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotCoordinator
	}
	if err != nil {
		return err
	}
	var original ExecutionTarget
	if json.Unmarshal(target, &original) != nil || original != in.Target {
		return ErrTargetMismatch
	}
	raw, _ := json.Marshal(in.Target)
	_, err = tx.Exec(ctx, `INSERT INTO collaboration_thread_executions(id,root_id,owner_user_id,workspace_id,parent_conversation_id,source_turn_id,conversation_id,turn_id,target,start_key,request_digest,state) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'dispatch_intent')`, in.ID, in.RootID, in.OwnerUserID, in.WorkspaceID, in.ParentConversationID, in.SourceTurnID, in.ConversationID, in.TurnID, raw, in.StartKey, in.RequestDigest)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE collaboration_roots SET active_count=active_count+1,thread_execution_count=thread_execution_count+1,revision=revision+1,updated_at=$2 WHERE id=$1`, root.ID, now)
	return err
}
