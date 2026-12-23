package documentsync

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

type stoppedRunRecorder interface {
	RecordStoppedRun(context.Context, SyncRun, Lease) error
}

func (r *PostgresRepository) RecordStoppedRun(ctx context.Context, run SyncRun, lease Lease) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer rollbackSyncTransaction(ctx, tx)
	if err = validateTerminalLease(ctx, tx, run.RootID, lease); err != nil {
		return err
	}
	var status RunStatus
	err = tx.QueryRow(ctx, `SELECT status FROM document_sync_runs WHERE id=$1 AND root_id=$2 FOR UPDATE`, run.ID, run.RootID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if status != RunRunning {
		return nil
	}
	if err = writeSyncRun(ctx, tx, run); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func validateTerminalLease(ctx context.Context, tx pgx.Tx, rootID string, lease Lease) error {
	var token, owner *string
	var live bool
	err := tx.QueryRow(ctx, `SELECT lease_token,lease_owner,COALESCE(lease_expires_at>now(),false) FROM document_sync_roots WHERE id=$1 FOR UPDATE`, rootID).Scan(&token, &owner, &live)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if live && (token == nil || owner == nil || *token != lease.Token || *owner != lease.Owner) {
		return ErrLeaseLost
	}
	return nil
}
