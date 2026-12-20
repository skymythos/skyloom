package environmentconfig

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) MutateVariables(ctx context.Context, id string, apply func([]SecretValue) (VariableMutation, error)) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var present string
	if err = tx.QueryRow(ctx, `SELECT id FROM environment_config_environments WHERE id=$1 FOR UPDATE`, id).Scan(&present); err != nil {
		return no(err)
	}
	rows, err := tx.Query(ctx, `SELECT environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at FROM environment_config_values WHERE environment_id=$1 AND user_id='' AND artifact_id='' AND artifact_kind IN ('','environment-variable')`, id)
	if err != nil {
		return err
	}
	records, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SecretValue, error) { return scanValue(row) })
	if err != nil {
		return err
	}
	mutation, err := apply(records)
	if err != nil {
		return err
	}
	if mutation.DeleteKey != "" {
		_, err = tx.Exec(ctx, `DELETE FROM environment_config_values WHERE environment_id=$1 AND key=$2 AND user_id='' AND artifact_id='' AND artifact_kind IN ('','environment-variable')`, id, mutation.DeleteKey)
		if err != nil {
			return err
		}
	}
	if v := mutation.Put; v != nil {
		_, err = tx.Exec(ctx, `INSERT INTO environment_config_values(environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at) VALUES($1,'','environment-variable','',$2,$3,$4,$5,$6,$7) ON CONFLICT(environment_id,user_id,artifact_kind,artifact_id,key) DO UPDATE SET ciphertext=EXCLUDED.ciphertext,key_version=EXCLUDED.key_version,revision=EXCLUDED.revision,updated_by=EXCLUDED.updated_by,updated_at=EXCLUDED.updated_at`, id, v.Key, v.Ciphertext, v.KeyVersion, v.Revision, v.UpdatedBy, v.UpdatedAt)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
