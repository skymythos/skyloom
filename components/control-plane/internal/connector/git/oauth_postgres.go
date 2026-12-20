package gitconnector

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

func scanOAuthConfig(row rowScanner) (oauthConfigRecord, error) {
	var v oauthConfigRecord
	err := row.Scan(&v.ConnectorID, &v.ClientID, &v.Ciphertext, &v.WrappedDEK, &v.KeyVersion, &v.Revision, &v.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}

const oauthConfigColumns = "connector_id,client_id,ciphertext,wrapped_dek,key_version,revision,updated_at"

func (r *PostgresRepository) GetOAuthConfig(ctx context.Context, id string) (oauthConfigRecord, error) {
	return scanOAuthConfig(r.query.QueryRow(ctx, "SELECT "+oauthConfigColumns+" FROM git_oauth_configs WHERE connector_id=$1", id))
}
func (r *PostgresRepository) SaveOAuthConfig(ctx context.Context, v oauthConfigRecord, expected uint64) (oauthConfigRecord, error) {
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, "INSERT INTO git_oauth_configs (connector_id,client_id,ciphertext,wrapped_dek,key_version,revision,updated_at) VALUES ($1,$2,$3,$4,$5,1,$6) ON CONFLICT DO NOTHING RETURNING "+oauthConfigColumns, v.ConnectorID, v.ClientID, v.Ciphertext, v.WrappedDEK, v.KeyVersion, v.UpdatedAt)
	} else {
		row = r.query.QueryRow(ctx, "UPDATE git_oauth_configs SET client_id=$2,ciphertext=$3,wrapped_dek=$4,key_version=$5,revision=revision+1,updated_at=$6 WHERE connector_id=$1 AND revision=$7 RETURNING "+oauthConfigColumns, v.ConnectorID, v.ClientID, v.Ciphertext, v.WrappedDEK, v.KeyVersion, v.UpdatedAt, expected)
	}
	saved, err := scanOAuthConfig(row)
	if errors.Is(err, ErrNotFound) {
		return saved, ErrRevisionConflict
	}
	return saved, err
}
func (r *PostgresRepository) SaveOAuthTransaction(ctx context.Context, v oauthTransactionRecord) error {
	_, err := r.query.Exec(ctx, "INSERT INTO git_oauth_transactions (state_hash,connector_id,user_id,ciphertext,wrapped_dek,key_version,return_to,redirect_uri,connector_revision,config_revision,credential_revision,expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)", v.StateHash, v.ConnectorID, v.UserID, v.Ciphertext, v.WrappedDEK, v.KeyVersion, v.ReturnTo, v.RedirectURI, v.ConnectorRevision, v.ConfigRevision, v.CredentialRevision, v.ExpiresAt)
	return err
}
func (r *PostgresRepository) TakeOAuthTransaction(ctx context.Context, hash, user string) (oauthTransactionRecord, error) {
	var v oauthTransactionRecord
	err := r.query.QueryRow(ctx, "DELETE FROM git_oauth_transactions WHERE state_hash=$1 AND user_id=$2 RETURNING state_hash,connector_id,user_id,ciphertext,wrapped_dek,key_version,return_to,redirect_uri,connector_revision,config_revision,credential_revision,expires_at", hash, user).Scan(&v.StateHash, &v.ConnectorID, &v.UserID, &v.Ciphertext, &v.WrappedDEK, &v.KeyVersion, &v.ReturnTo, &v.RedirectURI, &v.ConnectorRevision, &v.ConfigRevision, &v.CredentialRevision, &v.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}
func (r *PostgresRepository) CompleteOAuthCredential(ctx context.Context, t oauthTransactionRecord, v encryptedCredential) (encryptedCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return v, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockOAuthConfiguration(ctx, tx, t.ConnectorID, t.ConnectorRevision, t.ConfigRevision); err != nil {
		return encryptedCredential{}, err
	}
	revision, err := lockOAuthCredentialHead(ctx, tx, t, v)
	if err != nil {
		return v, err
	}
	v.Revision = revision + 1
	_, err = tx.Exec(ctx, "INSERT INTO user_git_credential_revisions(user_id,connector_id,revision,ciphertext,wrapped_dek,key_version,configured,updated_at,authorization_type,expires_at) VALUES($1,$2,$3,$4,$5,$6,true,$7,$8,$9)", v.UserID, v.ConnectorID, v.Revision, v.Ciphertext, v.WrappedDEK, v.KeyVersion, v.UpdatedAt, v.AuthorizationType, v.ExpiresAt)
	if err != nil {
		return v, err
	}
	if revision > 0 {
		_, err = tx.Exec(ctx, "UPDATE user_git_credentials SET configured=true,revision=$3,updated_at=$4 WHERE user_id=$1 AND connector_id=$2", v.UserID, v.ConnectorID, v.Revision, v.UpdatedAt)
		if err != nil {
			return v, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return v, err
	}
	return v, nil
}
func (r *PostgresRepository) MutateOAuthCredential(ctx context.Context, connector Connector, configRevision uint64, v encryptedCredential, fn func(encryptedCredential) (encryptedCredential, error)) (encryptedCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return v, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockOAuthConfiguration(ctx, tx, connector.ID, connector.Revision, configRevision); err != nil {
		return v, err
	}
	var revision uint64
	var configured bool
	err = tx.QueryRow(ctx, "SELECT revision,configured FROM user_git_credentials WHERE user_id=$1 AND connector_id=$2 FOR UPDATE", v.UserID, v.ConnectorID).Scan(&revision, &configured)
	if err != nil {
		return v, err
	}
	if !configured {
		return v, ErrRevisionConflict
	}
	current, err := oauthHistoryForUpdate(ctx, tx, v)
	if err != nil {
		return v, err
	}
	updated, err := fn(current)
	if err != nil {
		return v, err
	}
	_, err = tx.Exec(ctx, "UPDATE user_git_credential_revisions SET ciphertext=$4,wrapped_dek=$5,key_version=$6,expires_at=$7,updated_at=$8 WHERE user_id=$1 AND connector_id=$2 AND revision=$3", v.UserID, v.ConnectorID, v.Revision, updated.Ciphertext, updated.WrappedDEK, updated.KeyVersion, updated.ExpiresAt, updated.UpdatedAt)
	if err != nil {
		return v, err
	}
	if err = tx.Commit(ctx); err != nil {
		return v, err
	}
	return updated, nil
}

// lockOAuthConfiguration serializes changes to the connector and application configuration with credential operations.
func lockOAuthConfiguration(ctx context.Context, tx pgx.Tx, id string, connectorRevision, configRevision uint64) error {
	var revision uint64
	var enabled bool
	err := tx.QueryRow(ctx, "SELECT revision,enabled FROM git_connectors WHERE id=$1 FOR SHARE", id).Scan(&revision, &enabled)
	if err != nil || !enabled || revision != connectorRevision {
		return ErrRevisionConflict
	}
	err = tx.QueryRow(ctx, "SELECT revision FROM git_oauth_configs WHERE connector_id=$1 FOR SHARE", id).Scan(&revision)
	if err != nil || revision != configRevision {
		return ErrRevisionConflict
	}
	return nil
}
func lockOAuthCredentialHead(ctx context.Context, tx pgx.Tx, t oauthTransactionRecord, v encryptedCredential) (uint64, error) {
	var revision uint64
	err := tx.QueryRow(ctx, "SELECT revision FROM user_git_credentials WHERE user_id=$1 AND connector_id=$2 FOR UPDATE", v.UserID, v.ConnectorID).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) && t.CredentialRevision == 0 {
		tag, e := tx.Exec(ctx, "INSERT INTO user_git_credentials(user_id,connector_id,configured,revision,updated_at) VALUES($1,$2,true,1,$3) ON CONFLICT DO NOTHING", v.UserID, v.ConnectorID, v.UpdatedAt)
		if e != nil {
			return 0, e
		}
		if tag.RowsAffected() != 1 {
			return 0, ErrRevisionConflict
		}
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if revision != t.CredentialRevision {
		return 0, ErrRevisionConflict
	}
	return revision, nil
}
func oauthHistoryForUpdate(ctx context.Context, tx pgx.Tx, v encryptedCredential) (encryptedCredential, error) {
	current, err := scanCredential(tx.QueryRow(ctx, "SELECT "+credentialColumns+" FROM user_git_credential_revisions WHERE user_id=$1 AND connector_id=$2 AND revision=$3", v.UserID, v.ConnectorID, v.Revision))
	if err != nil || current.AuthorizationType != "oauth" {
		return v, ErrSecretUnavailable
	}
	var revoked bool
	err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM user_git_credential_revisions WHERE user_id=$1 AND connector_id=$2 AND revision>$3 AND NOT configured)", v.UserID, v.ConnectorID, v.Revision).Scan(&revoked)
	if err != nil {
		return v, ErrSecretUnavailable
	}
	if revoked {
		return v, ErrRevisionConflict
	}
	return current, nil
}
