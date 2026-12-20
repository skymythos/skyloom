package collaborationrun

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

// CoordinatorActivation 只保存执行定位。正文始终来自原会话/成员回执，不进入 PostgreSQL。
type CoordinatorActivation struct {
	ID, RootID, SessionID, InvocationID, ContinuationID, State string
	Target                                                     ExecutionTarget
	NativeTurnID                                               string
	RequirementRevision                                        int64
}

const coordinatorColumns = `id,root_id,session_id,invocation_id,target,COALESCE(continuation_id,''),state,native_turn_id,requirement_revision`

func scanCoordinator(row pgx.Row) (CoordinatorActivation, error) {
	var a CoordinatorActivation
	var raw []byte
	err := row.Scan(&a.ID, &a.RootID, &a.SessionID, &a.InvocationID, &raw, &a.ContinuationID, &a.State, &a.NativeTurnID, &a.RequirementRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	err = json.Unmarshal(raw, &a.Target)
	return a, err
}
func (r *PostgresRepository) Coordinator(ctx context.Context, root string) (CoordinatorActivation, error) {
	return scanCoordinator(r.pool.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE root_id=$1 ORDER BY ordinal DESC LIMIT 1`, root))
}
func (r *PostgresRepository) CoordinatorInvocation(ctx context.Context, invocation string) (CoordinatorActivation, error) {
	return scanCoordinator(r.pool.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE invocation_id=$1`, invocation))
}
func (r *PostgresRepository) CoordinatorRegistration(ctx context.Context, id string) (CoordinatorActivation, error) {
	return scanCoordinator(r.pool.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE id=$1`, id))
}

func (r *PostgresRepository) BindCoordinator(ctx context.Context, a CoordinatorActivation) error {
	if !validID(a.ID) || !validID(a.RootID) || !validID(a.SessionID) || !validID(a.InvocationID) || !validID(a.Target.ID) || a.Target.Generation < 1 {
		return ErrInvalid
	}
	return r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, a.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive {
			return ErrRootNotActive
		}
		raw, _ := json.Marshal(a.Target)
		_, err = tx.Exec(ctx, `INSERT INTO collaboration_coordinator_activations(id,root_id,session_id,invocation_id,target,state,requirement_revision) VALUES($1,$2,$3,$4,$5,'running',$6) ON CONFLICT DO NOTHING`, a.ID, a.RootID, a.SessionID, a.InvocationID, raw, root.RequirementRevision)
		if err != nil {
			return err
		}
		old, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE root_id=$1 AND continuation_id IS NULL AND native_turn_id=''`, a.RootID))
		if err != nil {
			return err
		}
		if old.ID != a.ID || old.InvocationID != a.InvocationID || old.SessionID != a.SessionID || old.Target != a.Target {
			return ErrIdempotencyConflict
		}
		return nil
	})
}

// EnqueueCoordinator 在同一事务锁住根与续接许可，然后建立持久启动意图。
// 续接确认丢失可重放同一意图；停止后的迟到请求绝不产生新意图。
func (r *PostgresRepository) EnqueueCoordinator(ctx context.Context, p ContinuationPermit) (CoordinatorActivation, error) {
	var result CoordinatorActivation
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, p.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		c, err := scanContinuation(tx.QueryRow(ctx, `SELECT `+continuationColumns+` FROM collaboration_continuations WHERE id=$1 FOR UPDATE`, p.ID))
		if err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if root.State != RootActive || root.AdmissionBlocked || root.deadlineExpired(now) {
			return ErrRootNotActive
		}
		if c.RootID != root.ID || c.State != ContinuationSubmitting || c.Fence != p.Fence {
			return ErrFenceMismatch
		}
		if !now.Before(p.ExpiresAt) || !now.Before(c.LeaseUntil) {
			return ErrLeaseExpired
		}
		old, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE continuation_id=$1`, p.ID))
		if err == nil {
			result = old
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		if root.Revision != p.RootRevision {
			return ErrFenceMismatch
		}
		last, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE root_id=$1 ORDER BY ordinal DESC LIMIT 1`, root.ID))
		if err != nil {
			return err
		}
		if last.State != "terminal" {
			return ErrConflict
		}
		id := "coordinator-" + digestOf(root.ID, p.ID)[:32]
		raw, _ := json.Marshal(last.Target)
		result, err = scanCoordinator(tx.QueryRow(ctx, `INSERT INTO collaboration_coordinator_activations(id,root_id,session_id,invocation_id,target,continuation_id,state,requirement_revision) VALUES($1,$2,$3,$1,$4,$5,'queued',$6) RETURNING `+coordinatorColumns, id, root.ID, last.SessionID, raw, p.ID, root.RequirementRevision))
		return err
	})
	return result, err
}

// BeginCoordinator 将 queued 单向变成 dispatching；重启/超时只能查原执行，不能再次 Start。
func (r *PostgresRepository) BeginCoordinator(ctx context.Context, id string) (CoordinatorActivation, error) {
	var result CoordinatorActivation
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		a, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE id=$1`, id))
		if err != nil {
			return err
		}
		root, err := getRoot(ctx, tx, a.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if root.State != RootActive || root.AdmissionBlocked || root.deadlineExpired(now) {
			return ErrRootNotActive
		}
		result, err = scanCoordinator(tx.QueryRow(ctx, `UPDATE collaboration_coordinator_activations SET state='dispatching' WHERE id=$1 AND state='queued' RETURNING `+coordinatorColumns, id))
		if errors.Is(err, ErrNotFound) {
			return ErrAlreadyDispatched
		}
		return err
	})
	return result, err
}
func (r *PostgresRepository) CompleteCoordinator(ctx context.Context, id string) error {
	return r.terminalCoordinator(ctx, id, false)
}
func (r *PostgresRepository) SuppressCoordinator(ctx context.Context, id string) error {
	return r.terminalCoordinator(ctx, id, true)
}
func (r *PostgresRepository) terminalCoordinator(ctx context.Context, id string, queued bool) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		a, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE id=$1`, id))
		if err != nil {
			return err
		}
		if _, err = getRoot(ctx, tx, a.RootID, " FOR UPDATE"); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_coordinator_activations SET state='terminal' WHERE id=$1 AND (($2 AND state='queued') OR (NOT $2 AND state IN ('running','dispatching','terminal')))`, id, queued); err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		return finalizeIfDrained(ctx, tx, a.RootID, now)
	})
}
func (r *PostgresRepository) PendingCoordinatorResults(ctx context.Context, root string) ([]string, error) {
	return scanIDs(ctx, r.pool, `SELECT d.id FROM collaboration_delegations d WHERE d.root_id=$1 AND d.state IN ('succeeded','failed','cancelled') AND NOT EXISTS(SELECT 1 FROM collaboration_continuation_items i WHERE i.delegation_id=d.id AND i.result_key='completion:'||d.completion_id) ORDER BY d.id`, root)
}

func (r *PostgresRepository) CoordinatorNeedsInput(ctx context.Context, root string) (bool, error) {
	var waiting bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM collaboration_delegations WHERE root_id=$1 AND state='waiting_input')`, root).Scan(&waiting)
	return waiting, err
}

// BindNativeCoordinator 记录真实 Main 回合，Main 永远不进入专业成员集合。
func (r *PostgresRepository) BindNativeCoordinator(ctx context.Context, a CoordinatorActivation) error {
	if !validID(a.ID) || !validID(a.NativeTurnID) || !validID(a.Target.ID) || a.Target.Generation < 1 {
		return ErrInvalid
	}
	return r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, a.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.ContractVersion != ContractFusionBot || root.State != RootActive || a.SessionID != root.CoordinatorSessionID {
			return ErrNotCoordinator
		}
		raw, _ := json.Marshal(a.Target)
		_, err = tx.Exec(ctx, `INSERT INTO collaboration_coordinator_activations(id,root_id,session_id,invocation_id,target,state,native_turn_id,requirement_revision) VALUES($1,$2,$3,$4,$5,'running',$6,$7) ON CONFLICT DO NOTHING`, a.ID, a.RootID, a.SessionID, a.InvocationID, raw, a.NativeTurnID, root.RequirementRevision)
		if err != nil {
			return err
		}
		old, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE id=$1`, a.ID))
		if err != nil {
			return err
		}
		if old.RootID != a.RootID || old.NativeTurnID != a.NativeTurnID || old.Target != a.Target {
			return ErrIdempotencyConflict
		}
		return nil
	})
}

func (r *PostgresRepository) BindNativeContinuation(ctx context.Context, id, turn string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		a, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE id=$1`, id))
		if err != nil {
			return err
		}
		root, err := getRoot(ctx, tx, a.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive || a.SessionID != root.CoordinatorSessionID || root.ContractVersion != ContractFusionBot {
			return ErrNotCoordinator
		}
		if a.NativeTurnID != "" && a.NativeTurnID != turn {
			return ErrIdempotencyConflict
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_coordinator_activations SET native_turn_id=$2 WHERE id=$1`, id, turn)
		return err
	})
}

const NativeRootBatchSize = 100

func (r *PostgresRepository) NativeRootsForReconciliation(ctx context.Context, after string) ([]string, error) {
	return scanIDs(ctx, r.pool, `SELECT id FROM collaboration_roots WHERE contract_version=2 AND state IN ('active','paused','cancelling') AND id > $1 ORDER BY id LIMIT $2`, after, NativeRootBatchSize)
}

// AcknowledgeNativeRequirement 只允许当前原生 Main 回合认领它确实读取过的需求版本。
func (r *PostgresRepository) AcknowledgeNativeRequirement(ctx context.Context, rootID, turnID string, revision int64) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if root.State != RootActive || root.RequirementRevision != revision {
			return ErrConflict
		}
		current, err := scanCoordinator(tx.QueryRow(ctx, `SELECT `+coordinatorColumns+` FROM collaboration_coordinator_activations WHERE root_id=$1 ORDER BY ordinal DESC LIMIT 1`, rootID))
		if err != nil {
			return err
		}
		if current.NativeTurnID != turnID || current.State == "terminal" {
			return ErrNotCoordinator
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_coordinator_activations SET requirement_revision=$2 WHERE id=$1`, current.ID, revision)
		return err
	})
}
