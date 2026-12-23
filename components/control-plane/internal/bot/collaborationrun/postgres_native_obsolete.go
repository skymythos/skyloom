package collaborationrun

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// SuppressUnacceptedNativeContinuation 收敛已确认未被 Runner 接纳且来源批次已失效的启动意图。
// 调用者必须先核对稳定幂等键不存在，并确认原批次已不可投递；超时或会话忙不能调用。
// 输入为原激活身份与当前续接 fence；原子置终态并撤销旧 fence，保留 NativeTurnID 审计。
// 例如同一失效批次重复提交 → 幂等成功；旧 fence 或已提交执行 → 拒绝，原状态不变。
// 此操作不完成或取消 Root，也不将“未启动”伪装成一次成功执行。
func (r *PostgresRepository) SuppressUnacceptedNativeContinuation(ctx context.Context, expected CoordinatorActivation, fence int64) error {
	if !validID(expected.ID) || !validID(expected.RootID) || !validID(expected.ContinuationID) || !validID(expected.NativeTurnID) || fence < 1 {
		return ErrInvalid
	}
	return r.withTx(ctx, func(tx pgx.Tx) error {
		return r.suppressUnacceptedNativeLocked(ctx, tx, expected, fence)
	})
}

func (r *PostgresRepository) suppressUnacceptedNativeLocked(ctx context.Context, tx pgx.Tx, expected CoordinatorActivation, fence int64) error {
	root, err := getRoot(ctx, tx, expected.RootID, " FOR UPDATE")
	if err != nil {
		return err
	}
	current, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE id=$1 FOR UPDATE`, expected.ID))
	if err != nil {
		return err
	}
	if !sameUnacceptedNativeCoordinator(current, expected) {
		return ErrIdempotencyConflict
	}
	continuation, err := scanContinuation(tx.QueryRow(ctx, `SELECT `+continuationColumns+` FROM collaboration_continuations WHERE id=$1 FOR UPDATE`, current.ContinuationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if current.State == "terminal" && continuation.State == ContinuationSuppressed && continuation.Fence == fence+1 && continuation.TurnRef == "" {
		return nil
	}
	return r.suppressUnacceptedNative(ctx, tx, root, current, continuation, fence)
}

func sameUnacceptedNativeCoordinator(current, expected CoordinatorActivation) bool {
	return current.ID == expected.ID && current.RootID == expected.RootID && current.ContinuationID == expected.ContinuationID &&
		current.SessionID == expected.SessionID && current.InvocationID == expected.InvocationID && current.Target == expected.Target && current.NativeTurnID == expected.NativeTurnID
}

func (r *PostgresRepository) suppressUnacceptedNative(ctx context.Context, tx pgx.Tx, root Root, current CoordinatorActivation, continuation Continuation, fence int64) error {
	if err := unacceptedNativeState(root, current, continuation, fence); err != nil {
		return err
	}
	now, err := r.txNow(ctx, tx)
	if err != nil {
		return err
	}
	if !now.Before(continuation.LeaseUntil) {
		return ErrLeaseExpired
	}
	if _, err = tx.Exec(ctx, `UPDATE collaboration_continuations SET state='suppressed',fence=fence+1,lease_owner='',lease_until=$2,updated_at=$2 WHERE id=$1`, continuation.ID, now); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE collaboration_coordinator_activations SET state='terminal' WHERE id=$1`, current.ID); err != nil {
		return err
	}
	return addEvent(ctx, tx, root.ID, "", "native.continuation.obsolete:"+current.ID, "native.continuation.obsolete", nativeContinuationEvent{ActivationID: current.ID, ContinuationID: continuation.ID}, now)
}

func unacceptedNativeState(root Root, current CoordinatorActivation, continuation Continuation, fence int64) error {
	if root.State != RootActive || root.ContractVersion != ContractFusionBot || current.SessionID != root.CoordinatorSessionID {
		return ErrRootNotActive
	}
	if continuation.RootID != root.ID || continuation.State != ContinuationSubmitting || continuation.Fence != fence || continuation.TurnRef != "" {
		return ErrFenceMismatch
	}
	if current.State != "queued" && current.State != "dispatching" {
		return ErrConflict
	}
	return nil
}
