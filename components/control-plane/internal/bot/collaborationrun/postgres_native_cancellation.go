package collaborationrun

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// NativeContinuationReceiptIDs 只读取指定 Root 在该续轮持久登记的 Thread 回执身份，不从客户端补造。
func (r *PostgresRepository) NativeContinuationReceiptIDs(ctx context.Context, root, continuation string) ([]string, error) {
	ids, err := scanIDs(ctx, r.pool, `SELECT receipt_id FROM collaboration_thread_continuation_receipts WHERE root_id=$1 AND continuation_id=$2 ORDER BY receipt_id`, root, continuation)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 || len(ids) > 3 {
		return nil, ErrExecutionUnverifiable
	}
	return ids, nil
}

// CancelUnacceptedNativeContinuation 仅在调用方取得 Runner 批次撤销且原 Turn 不存在的证明后结算。
// 同事务重验取消状态及原激活/目标/批次身份，再撤销 fence；未知或已有执行引用均保留义务。
func (r *PostgresRepository) CancelUnacceptedNativeContinuation(ctx context.Context, expected CoordinatorActivation) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		return r.cancelUnacceptedNativeContinuationLocked(ctx, tx, expected)
	})
}

func (r *PostgresRepository) cancelUnacceptedNativeContinuationLocked(ctx context.Context, tx pgx.Tx, expected CoordinatorActivation) error {
	root, err := getRoot(ctx, tx, expected.RootID, " FOR UPDATE")
	if err != nil {
		return err
	}
	current, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE id=$1 FOR UPDATE`, expected.ID))
	if err != nil {
		return err
	}
	continuation, err := scanContinuation(tx.QueryRow(ctx, `SELECT `+continuationColumns+` FROM collaboration_continuations WHERE id=$1 FOR UPDATE`, current.ContinuationID))
	if err != nil {
		return err
	}
	done, err := nativeCancellationState(root, current, expected, continuation)
	if err != nil || done {
		return err
	}
	now, err := r.txNow(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE collaboration_continuations SET state='suppressed',fence=fence+1,lease_owner='',lease_until=$2,updated_at=$2 WHERE id=$1`, continuation.ID, now); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE collaboration_coordinator_activations SET state='terminal' WHERE id=$1`, current.ID); err != nil {
		return err
	}
	if err = addEvent(ctx, tx, root.ID, "", "native.continuation.cancelled:"+current.ID, "native.continuation.cancelled", nativeContinuationEvent{ActivationID: current.ID, ContinuationID: continuation.ID}, now); err != nil {
		return err
	}
	return finalizeIfDrained(ctx, tx, root.ID, now)
}

func nativeCancellationState(root Root, current, expected CoordinatorActivation, continuation Continuation) (bool, error) {
	if !nativeCancellationIdentityMatches(root, current, expected) {
		return false, ErrConflict
	}
	if continuation.RootID != root.ID || continuation.TurnRef != "" {
		return false, ErrExecutionUnverifiable
	}
	switch continuation.State {
	case ContinuationSubmitting, ContinuationSuppressed:
	default:
		return false, ErrExecutionUnverifiable
	}
	if current.State == "terminal" && continuation.State == ContinuationSuppressed {
		switch root.State {
		case RootCancelling, RootCancelled, RootExpired:
			return true, nil
		default:
			return false, ErrConflict
		}
	}
	if root.State != RootCancelling {
		return false, ErrConflict
	}
	switch current.State {
	case "queued", "dispatching":
		return false, nil
	default:
		return false, ErrConflict
	}
}

func nativeCancellationIdentityMatches(root Root, current, expected CoordinatorActivation) bool {
	return root.ContractVersion == ContractFusionBot && current.SessionID == root.ConversationID && sameUnacceptedNativeCoordinator(current, expected)
}
