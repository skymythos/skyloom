package collaborationrun

import (
	"context"

	"github.com/jackc/pgx/v5"
)

const idleNativeObligationsSQL = `SELECT
 (SELECT count(*) FROM collaboration_continuations WHERE root_id=$1 AND state='submitting')
 +(SELECT count(*) FROM collaboration_coordinator_activations WHERE root_id=$1 AND state<>'terminal')
 +(SELECT count(*) FROM collaboration_thread_executions WHERE root_id=$1)
 +(SELECT count(*) FROM collaboration_enrollment_intents WHERE root_id=$1 AND (state IN ('preparing','prepared') OR (state='joined' AND dispatch_state='pending')))
 +(SELECT count(*) FROM collaboration_work_notices WHERE root_id=$1 AND state='pending')`

// CancelIdleNativeRoot closes a stopped response's empty Root without cancelling
// newly admitted work. Registered Thread history remains supervised until its
// delivery continues the coordinator; terminal observation alone is not receipt acknowledgement. Admission and this final revision check share the Root lock.
func (r *PostgresRepository) CancelIdleNativeRoot(ctx context.Context, expected Root) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, expected.ID, " FOR UPDATE")
		if err != nil {
			return err
		}
		if !idleNativeSnapshotMatches(root, expected) {
			return nil
		}
		var pending int
		if err = tx.QueryRow(ctx, idleNativeObligationsSQL, root.ID).Scan(&pending); err != nil {
			return err
		}
		if pending != 0 {
			return nil
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_roots SET state='cancelling',stop_kind='cancel',stop_reason='native_main_input_stopped_idle',revision=revision+1,updated_at=$2 WHERE id=$1`, root.ID, now); err != nil {
			return err
		}
		if err = addEvent(ctx, tx, root.ID, "", "root.stopping", "root.stopping", rootStoppingEvent{Kind: string(StopCancel), Reason: "native_main_input_stopped_idle"}, now); err != nil {
			return err
		}
		return finalizeIfDrained(ctx, tx, root.ID, now)
	})
}

func idleNativeSnapshotMatches(current, expected Root) bool {
	return current.ContractVersion == ContractFusionBot && current.State == RootActive && current.Revision == expected.Revision && current.ActiveCount == 0
}
