package gitconnector

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_git_connectors.sql
var migration string

//go:embed migrations/003_git_oauth.sql
var oauthMigration string

type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}
type PostgresRepository struct {
	pool  *pgxpool.Pool
	query pgQuerier
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool, query: pool}
}
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	_, err := r.query.Exec(ctx, migration+"\n"+workspaceCredentialMigration+"\n"+oauthMigration)
	return err
}

type rowScanner interface{ Scan(...any) error }

func scanConnector(row rowScanner) (Connector, error) {
	var value Connector
	err := row.Scan(&value.ID, &value.Name, &value.Provider, &value.BaseURL, &value.APIBaseURL, &value.Enabled, &value.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Connector{}, ErrNotFound
	}
	return value, err
}

const connectorColumns = "id,name,provider,base_url,api_base_url,enabled,revision"

func (r *PostgresRepository) ListConnectors(ctx context.Context) ([]Connector, error) {
	rows, err := r.query.Query(ctx, "SELECT "+connectorColumns+" FROM git_connectors ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Connector{}
	for rows.Next() {
		value, scanErr := scanConnector(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) GetConnector(ctx context.Context, id string) (Connector, error) {
	return scanConnector(r.query.QueryRow(ctx, "SELECT "+connectorColumns+" FROM git_connectors WHERE id=$1", id))
}
func (r *PostgresRepository) SaveConnector(ctx context.Context, value Connector, expected uint64) (Connector, error) {
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, "INSERT INTO git_connectors(id,name,provider,base_url,api_base_url,enabled,revision) VALUES($1,$2,$3,$4,$5,$6,1) ON CONFLICT DO NOTHING RETURNING "+connectorColumns, value.ID, value.Name, value.Provider, value.BaseURL, value.APIBaseURL, value.Enabled)
	} else {
		row = r.query.QueryRow(ctx, "UPDATE git_connectors SET name=$2,provider=$3,base_url=$4,api_base_url=$5,enabled=$6,revision=revision+1,updated_at=now() WHERE id=$1 AND revision=$7 RETURNING "+connectorColumns, value.ID, value.Name, value.Provider, value.BaseURL, value.APIBaseURL, value.Enabled, expected)
	}
	saved, err := scanConnector(row)
	if errors.Is(err, ErrNotFound) {
		return Connector{}, ErrRevisionConflict
	}
	return saved, err
}

const credentialColumns = "user_id,connector_id,COALESCE(ciphertext,''),COALESCE(wrapped_dek,''),COALESCE(key_version,''),configured,revision,updated_at,authorization_type,expires_at"
const qualifiedCredentialColumns = "r.user_id,r.connector_id," + qualifiedEncryptedColumns + ",r.configured,r.revision,r.updated_at,r.authorization_type,r.expires_at"
const qualifiedEncryptedColumns = "COALESCE(r.ciphertext,''),COALESCE(r.wrapped_dek,''),COALESCE(r.key_version,'')"

func scanCredential(row rowScanner) (encryptedCredential, error) {
	var value encryptedCredential
	err := row.Scan(&value.UserID, &value.ConnectorID, &value.Ciphertext, &value.WrappedDEK, &value.KeyVersion, &value.Configured, &value.Revision, &value.UpdatedAt, &value.AuthorizationType, &value.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return encryptedCredential{}, ErrNotFound
	}
	return value, err
}
func (r *PostgresRepository) ListCredentials(ctx context.Context, userID string) ([]encryptedCredential, error) {
	rows, err := r.query.Query(ctx, "SELECT "+qualifiedCredentialColumns+" FROM user_git_credentials c JOIN user_git_credential_revisions r ON r.user_id=c.user_id AND r.connector_id=c.connector_id AND r.revision=c.revision WHERE c.user_id=$1 ORDER BY c.connector_id", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []encryptedCredential{}
	for rows.Next() {
		value, scanErr := scanCredential(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) GetCredential(ctx context.Context, userID, connectorID string, revision uint64) (encryptedCredential, error) {
	if revision == 0 {
		return scanCredential(r.query.QueryRow(ctx, "SELECT "+qualifiedCredentialColumns+" FROM user_git_credentials c JOIN user_git_credential_revisions r ON r.user_id=c.user_id AND r.connector_id=c.connector_id AND r.revision=c.revision WHERE c.user_id=$1 AND c.connector_id=$2", userID, connectorID))
	}
	return scanCredential(r.query.QueryRow(ctx, "SELECT "+qualifiedCredentialColumns+" FROM user_git_credentials c JOIN user_git_credential_revisions r ON r.user_id=c.user_id AND r.connector_id=c.connector_id WHERE c.user_id=$1 AND c.connector_id=$2 AND r.revision=$3 AND c.configured=true AND NOT EXISTS (SELECT 1 FROM user_git_credential_revisions revoked WHERE revoked.user_id=$1 AND revoked.connector_id=$2 AND revoked.revision>$3 AND NOT revoked.configured)", userID, connectorID, revision))
}
func (r *PostgresRepository) SaveCredential(ctx context.Context, value encryptedCredential, expected uint64) (encryptedCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return encryptedCredential{}, err
	}
	defer tx.Rollback(ctx)
	var current uint64
	lockErr := tx.QueryRow(ctx, "SELECT revision FROM user_git_credentials WHERE user_id=$1 AND connector_id=$2 FOR UPDATE", value.UserID, value.ConnectorID).Scan(&current)
	if expected == 0 && errors.Is(lockErr, pgx.ErrNoRows) {
		var tag pgconn.CommandTag
		tag, err = tx.Exec(ctx, "INSERT INTO user_git_credentials(user_id,connector_id,configured,revision,updated_at) VALUES($1,$2,true,1,$3) ON CONFLICT DO NOTHING", value.UserID, value.ConnectorID, value.UpdatedAt)
		if err == nil && tag.RowsAffected() != 1 {
			return encryptedCredential{}, ErrRevisionConflict
		}
		current = 0
	} else if lockErr != nil {
		return encryptedCredential{}, lockErr
	} else if current != expected {
		return encryptedCredential{}, ErrRevisionConflict
	}
	if err != nil {
		return encryptedCredential{}, err
	}
	value.Revision = expected + 1
	_, err = tx.Exec(ctx, "INSERT INTO user_git_credential_revisions(user_id,connector_id,revision,ciphertext,wrapped_dek,key_version,configured,updated_at,authorization_type,expires_at) VALUES($1,$2,$3,$4,$5,$6,true,$7,$8,$9)", value.UserID, value.ConnectorID, value.Revision, value.Ciphertext, value.WrappedDEK, value.KeyVersion, value.UpdatedAt, value.AuthorizationType, value.ExpiresAt)
	if err != nil {
		return encryptedCredential{}, err
	}
	if expected > 0 {
		tag, updateErr := tx.Exec(ctx, "UPDATE user_git_credentials SET configured=true,revision=$3,updated_at=$4 WHERE user_id=$1 AND connector_id=$2 AND revision=$5", value.UserID, value.ConnectorID, value.Revision, value.UpdatedAt, expected)
		if updateErr != nil {
			return encryptedCredential{}, updateErr
		}
		if tag.RowsAffected() != 1 {
			return encryptedCredential{}, ErrRevisionConflict
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return encryptedCredential{}, err
	}
	return value, nil
}
func (r *PostgresRepository) DeleteCredential(ctx context.Context, userID, connectorID string, expected uint64, now time.Time) (encryptedCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return encryptedCredential{}, err
	}
	defer tx.Rollback(ctx)
	var current uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM user_git_credentials WHERE user_id=$1 AND connector_id=$2 FOR UPDATE", userID, connectorID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return encryptedCredential{}, ErrNotFound
	} else if err != nil {
		return encryptedCredential{}, err
	}
	if current != expected {
		return encryptedCredential{}, ErrRevisionConflict
	}
	revision := expected + 1
	_, err = tx.Exec(ctx, "INSERT INTO user_git_credential_revisions(user_id,connector_id,revision,configured,updated_at) VALUES($1,$2,$3,false,$4)", userID, connectorID, revision, now)
	if err != nil {
		return encryptedCredential{}, err
	}
	_, err = tx.Exec(ctx, "UPDATE user_git_credentials SET configured=false,revision=$3,updated_at=$4 WHERE user_id=$1 AND connector_id=$2", userID, connectorID, revision, now)
	if err != nil {
		return encryptedCredential{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return encryptedCredential{}, err
	}
	return encryptedCredential{UserID: userID, ConnectorID: connectorID, Configured: false, Revision: revision, UpdatedAt: now}, nil
}
