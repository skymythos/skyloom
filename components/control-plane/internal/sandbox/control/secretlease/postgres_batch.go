package secretlease

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5"
)

func (b *PostgresBroker) PrepareBatch(ctx context.Context, references []sandbox.SecretLeaseRef) (sandbox.SecretLeasePreparation, error) {
	if err := ctx.Err(); err != nil {
		return sandbox.SecretLeasePreparation{}, err
	}
	if len(references) == 0 {
		return sandbox.SecretLeasePreparation{}, sandbox.ErrSecretLeaseNotFound
	}

	tx, err := b.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return sandbox.SecretLeasePreparation{}, fmt.Errorf("begin secret lease batch preparation: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	preparation, err := b.prepareBatchTx(ctx, tx, references)
	if err != nil {
		return sandbox.SecretLeasePreparation{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return sandbox.SecretLeasePreparation{}, fmt.Errorf("commit secret lease batch preparation: %w", err)
	}
	return preparation, nil
}

func (b *PostgresBroker) prepareBatchTx(ctx context.Context, tx pgx.Tx, references []sandbox.SecretLeaseRef) (sandbox.SecretLeasePreparation, error) {
	leaseIDs := uniqueLeaseIDs(references)
	leases, err := loadLockedBatchLeases(ctx, tx, leaseIDs)
	if err != nil {
		return sandbox.SecretLeasePreparation{}, err
	}
	materials, err := b.decryptBatchMaterials(ctx, leases, references)
	if err != nil {
		return sandbox.SecretLeasePreparation{}, err
	}
	reservationID, err := persistBatchReservation(ctx, tx, b.now().UTC(), leaseIDs, references)
	if err != nil {
		return sandbox.SecretLeasePreparation{}, err
	}
	return sandbox.SecretLeasePreparation{ID: reservationID, Materials: materials}, nil
}

func loadLockedBatchLeases(ctx context.Context, tx pgx.Tx, leaseIDs []string) (map[string]storedLease, error) {
	rows, err := tx.Query(ctx, "SELECT "+leaseColumns+" FROM secret_leases WHERE lease_id=ANY($1) ORDER BY lease_id FOR UPDATE", leaseIDs)
	if err != nil {
		return nil, fmt.Errorf("lock secret lease batch: %w", err)
	}
	defer rows.Close()
	leases := make(map[string]storedLease, len(leaseIDs))
	for rows.Next() {
		lease, scanErr := scanLease(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		leases[lease.reference.LeaseID] = lease
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("read secret lease batch: %w", rowsErr)
	}
	return leases, nil
}

func (b *PostgresBroker) decryptBatchMaterials(ctx context.Context, leases map[string]storedLease, references []sandbox.SecretLeaseRef) ([]sandbox.SecretMaterial, error) {
	now := b.now().UTC()
	materials := make([]sandbox.SecretMaterial, len(references))
	for index, reference := range references {
		lease, exists := leases[reference.LeaseID]
		if !exists || reference.LeaseID == "" {
			return nil, sandbox.ErrSecretLeaseNotFound
		}
		if err := validateExchange(lease, reference, reference.Audience, now); err != nil {
			return nil, err
		}
		material, err := b.decrypt(ctx, lease)
		if err != nil {
			return nil, err
		}
		materials[index] = material
	}
	return materials, nil
}

func persistBatchReservation(ctx context.Context, tx pgx.Tx, now time.Time, leaseIDs []string, references []sandbox.SecretLeaseRef) (string, error) {
	reservationID, err := opaqueID("reservation_")
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO secret_lease_reservations(reservation_id,state,created_at)
VALUES($1,'prepared',$2)`, reservationID, now); err != nil {
		return "", fmt.Errorf("persist secret lease reservation: %w", err)
	}
	for index, reference := range references {
		if _, err = tx.Exec(ctx, `INSERT INTO secret_lease_reservation_items(reservation_id,position,lease_id)
VALUES($1,$2,$3)`, reservationID, index, reference.LeaseID); err != nil {
			return "", fmt.Errorf("persist secret lease reservation item: %w", err)
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE secret_leases SET reservation_id=$1
WHERE lease_id=ANY($2) AND reservation_id IS NULL AND consumed_at IS NULL AND revoked_at IS NULL`, reservationID, leaseIDs)
	if err != nil {
		return "", fmt.Errorf("reserve secret lease batch: %w", err)
	}
	if tag.RowsAffected() != int64(len(leaseIDs)) {
		return "", sandbox.ErrSecretLeaseConsumed
	}
	return reservationID, nil
}

func (b *PostgresBroker) CommitBatch(ctx context.Context, reservationID string) error {
	reservationID = strings.TrimSpace(reservationID)
	if reservationID == "" {
		return sandbox.ErrSecretLeaseNotFound
	}
	tx, err := b.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin secret lease batch commit: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err = b.commitBatchTx(ctx, tx, reservationID); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit secret lease batch: %w", err)
	}
	return nil
}

func (b *PostgresBroker) commitBatchTx(ctx context.Context, tx pgx.Tx, reservationID string) error {
	var state string
	if err := tx.QueryRow(ctx, `SELECT state FROM secret_lease_reservations
WHERE reservation_id=$1 FOR UPDATE`, reservationID).Scan(&state); errors.Is(err, pgx.ErrNoRows) {
		return sandbox.ErrSecretLeaseNotFound
	} else if err != nil {
		return fmt.Errorf("read secret lease reservation: %w", err)
	}
	if state == "committed" {
		return nil
	}
	if state != "prepared" {
		return sandbox.ErrSecretLeaseNotFound
	}
	now := b.now().UTC()
	tag, err := tx.Exec(ctx, `UPDATE secret_leases
SET consumed_at=CASE WHEN one_time THEN $2 ELSE consumed_at END,
    material_ciphertext=CASE WHEN one_time THEN NULL ELSE material_ciphertext END,
    reservation_id=NULL
WHERE reservation_id=$1`, reservationID, now)
	if err != nil {
		return fmt.Errorf("commit reserved secret leases: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return sandbox.ErrSecretLeaseNotFound
	}
	if _, err = tx.Exec(ctx, `UPDATE secret_lease_reservations
SET state='committed',finalized_at=$2 WHERE reservation_id=$1`, reservationID, now); err != nil {
		return fmt.Errorf("finalize secret lease reservation: %w", err)
	}
	return nil
}

func (b *PostgresBroker) AbortBatch(ctx context.Context, reservationID string) error {
	reservationID = strings.TrimSpace(reservationID)
	if reservationID == "" {
		return nil
	}
	tx, err := b.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin secret lease batch abort: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err = b.abortBatchTx(ctx, tx, reservationID); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit secret lease batch abort: %w", err)
	}
	return nil
}

func (b *PostgresBroker) abortBatchTx(ctx context.Context, tx pgx.Tx, reservationID string) error {
	var state string
	if err := tx.QueryRow(ctx, `SELECT state FROM secret_lease_reservations
WHERE reservation_id=$1 FOR UPDATE`, reservationID).Scan(&state); errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return fmt.Errorf("read secret lease reservation: %w", err)
	}
	if state != "prepared" {
		return nil
	}
	now := b.now().UTC()
	if _, err := tx.Exec(ctx, `UPDATE secret_leases SET reservation_id=NULL
WHERE reservation_id=$1`, reservationID); err != nil {
		return fmt.Errorf("release secret lease reservation: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE secret_lease_reservations
SET state='aborted',finalized_at=$2 WHERE reservation_id=$1`, reservationID, now); err != nil {
		return fmt.Errorf("abort secret lease reservation: %w", err)
	}
	return nil
}
