package customconnector

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		body, readErr := migrations.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			return readErr
		}
		if _, err = r.pool.Exec(ctx, string(body)); err != nil {
			return fmt.Errorf("migrate custom connector %s: %w", entry.Name(), err)
		}
	}
	return nil
}

const connectorColumns = `c.id,c.workspace_id,c.name,c.description,c.environment_name,c.authorization_url,c.token_url,c.client_id,c.scopes,c.notification_origins,c.exposed,c.revision,c.updated_by::text,c.updated_at,COALESCE(s.ciphertext,''),COALESCE(s.key_version,'')`

type scanner interface{ Scan(...any) error }

func scanConnector(row scanner) (connectorRecord, error) {
	var value connectorRecord
	err := row.Scan(&value.ID, &value.WorkspaceID, &value.Name, &value.Description, &value.EnvironmentName, &value.AuthorizationURL, &value.TokenURL, &value.ClientID, &value.Scopes, &value.NotificationOrigins, &value.Exposed, &value.Revision, &value.UpdatedBy, &value.UpdatedAt, &value.Secret.Ciphertext, &value.Secret.KeyVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return connectorRecord{}, ErrNotFound
	}
	return value, err
}
func (r *PostgresRepository) ListConnectors(ctx context.Context, workspaceID string, includeHidden bool) ([]connectorRecord, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+connectorColumns+` FROM custom_connector.connectors c LEFT JOIN custom_connector.client_secrets s ON s.workspace_id=c.workspace_id AND s.connector_id=c.id WHERE c.workspace_id=$1 AND ($2 OR c.exposed=true) ORDER BY c.name,c.id`, workspaceID, includeHidden)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []connectorRecord{}
	for rows.Next() {
		value, scanErr := scanConnector(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) GetConnector(ctx context.Context, workspaceID, connectorID string) (connectorRecord, error) {
	return scanConnector(r.pool.QueryRow(ctx, `SELECT `+connectorColumns+` FROM custom_connector.connectors c LEFT JOIN custom_connector.client_secrets s ON s.workspace_id=c.workspace_id AND s.connector_id=c.id WHERE c.workspace_id=$1 AND c.id=$2`, workspaceID, connectorID))
}
func (r *PostgresRepository) SaveConnector(ctx context.Context, value connectorRecord, secret *tokenEnvelope, expected uint64) (connectorRecord, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return connectorRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	revision := expected + 1
	var tag pgconn.CommandTag
	if expected == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO custom_connector.connectors(workspace_id,id,name,description,environment_name,authorization_url,token_url,client_id,scopes,exposed,revision,updated_by,updated_at,notification_origins) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,1,$11,$12,COALESCE($13::text[],'{}')) ON CONFLICT DO NOTHING`, value.WorkspaceID, value.ID, value.Name, value.Description, value.EnvironmentName, value.AuthorizationURL, value.TokenURL, value.ClientID, value.Scopes, value.Exposed, value.UpdatedBy, value.UpdatedAt, value.NotificationOrigins)
	} else {
		tag, err = tx.Exec(ctx, `UPDATE custom_connector.connectors SET name=$3,description=$4,environment_name=$5,authorization_url=$6,token_url=$7,client_id=$8,scopes=$9,exposed=$10,revision=$11,updated_by=$12,updated_at=$13,notification_origins=COALESCE($15::text[],'{}') WHERE workspace_id=$1 AND id=$2 AND revision=$14`, value.WorkspaceID, value.ID, value.Name, value.Description, value.EnvironmentName, value.AuthorizationURL, value.TokenURL, value.ClientID, value.Scopes, value.Exposed, revision, value.UpdatedBy, value.UpdatedAt, expected, value.NotificationOrigins)
	}
	if err != nil {
		return connectorRecord{}, err
	}
	if tag.RowsAffected() != 1 {
		return connectorRecord{}, ErrRevisionConflict
	}
	if secret != nil {
		_, err = tx.Exec(ctx, `INSERT INTO custom_connector.client_secrets(workspace_id,connector_id,ciphertext,key_version,updated_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(workspace_id,connector_id) DO UPDATE SET ciphertext=EXCLUDED.ciphertext,key_version=EXCLUDED.key_version,updated_at=EXCLUDED.updated_at`, value.WorkspaceID, value.ID, secret.Ciphertext, secret.KeyVersion, value.UpdatedAt)
		if err != nil {
			return connectorRecord{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return connectorRecord{}, err
	}
	return r.GetConnector(ctx, value.WorkspaceID, value.ID)
}
func (r *PostgresRepository) DeleteConnector(ctx context.Context, workspaceID, connectorID string, expected uint64) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM custom_connector.connectors WHERE workspace_id=$1 AND id=$2 AND revision=$3`, workspaceID, connectorID, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		if _, getErr := r.GetConnector(ctx, workspaceID, connectorID); errors.Is(getErr, ErrNotFound) {
			return ErrNotFound
		}
		return ErrRevisionConflict
	}
	return nil
}

func (r *PostgresRepository) CreateAuthorization(ctx context.Context, value authorizationTransaction) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO custom_connector.oauth_transactions(id,state_hash,verifier_ciphertext,verifier_key_version,workspace_id,connector_id,connector_revision,owner_user_id,return_to,redirect_uri,created_at,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, value.ID, value.StateHash, value.Verifier.Ciphertext, value.Verifier.KeyVersion, value.WorkspaceID, value.ConnectorID, value.ConnectorRevision, value.OwnerUserID, value.ReturnTo, value.RedirectURI, value.CreatedAt, value.ExpiresAt)
	return err
}
func (r *PostgresRepository) ConsumeAuthorization(ctx context.Context, hash []byte, now time.Time) (authorizationTransaction, error) {
	var value authorizationTransaction
	// 与消费 state 同一快照读取授权版本；撤权事务还会作废所有未消费 state。
	err := r.pool.QueryRow(ctx, `UPDATE custom_connector.oauth_transactions t SET consumed_at=$2 WHERE state_hash=$1 AND consumed_at IS NULL AND expires_at>$2 RETURNING id,state_hash,verifier_ciphertext,verifier_key_version,workspace_id,connector_id,connector_revision,owner_user_id::text,return_to,redirect_uri,created_at,expires_at,consumed_at,COALESCE((SELECT a.revision FROM custom_connector.user_authorizations a WHERE a.owner_user_id=t.owner_user_id AND a.workspace_id=t.workspace_id AND a.connector_id=t.connector_id),0)`, hash, now).Scan(&value.ID, &value.StateHash, &value.Verifier.Ciphertext, &value.Verifier.KeyVersion, &value.WorkspaceID, &value.ConnectorID, &value.ConnectorRevision, &value.OwnerUserID, &value.ReturnTo, &value.RedirectURI, &value.CreatedAt, &value.ExpiresAt, &value.ConsumedAt, &value.AuthorizationRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return authorizationTransaction{}, ErrAuthorization
	}
	return value, err
}

const authorizationColumns = `a.connector_id,a.workspace_id,c.name,c.environment_name,a.configured,a.granted_scopes,a.expires_at,a.revision,a.updated_at,a.owner_user_id::text,COALESCE(r.ciphertext,''),COALESCE(r.key_version,''),a.refresh_started_at,clock_timestamp()`

func scanAuthorization(row scanner) (authorizationRecord, error) {
	var value authorizationRecord
	err := row.Scan(&value.ConnectorID, &value.WorkspaceID, &value.Name, &value.EnvironmentName, &value.Configured, &value.GrantedScopes, &value.ExpiresAt, &value.Revision, &value.UpdatedAt, &value.OwnerUserID, &value.Token.Ciphertext, &value.Token.KeyVersion, &value.RefreshStartedAt, &value.ObservedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return authorizationRecord{}, ErrNotFound
	}
	return value, err
}
func (r *PostgresRepository) ListAuthorizations(ctx context.Context, userID, workspaceID string) ([]authorizationRecord, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+authorizationColumns+` FROM custom_connector.user_authorizations a JOIN custom_connector.connectors c ON c.workspace_id=a.workspace_id AND c.id=a.connector_id JOIN custom_connector.user_authorization_revisions r ON r.owner_user_id=a.owner_user_id AND r.workspace_id=a.workspace_id AND r.connector_id=a.connector_id AND r.revision=a.revision WHERE a.owner_user_id=$1 AND a.workspace_id=$2 ORDER BY a.updated_at DESC,a.connector_id`, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []authorizationRecord{}
	for rows.Next() {
		value, scanErr := scanAuthorization(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) GetAuthorization(ctx context.Context, userID, workspaceID, connectorID string) (authorizationRecord, error) {
	return scanAuthorization(r.pool.QueryRow(ctx, `SELECT `+authorizationColumns+` FROM custom_connector.user_authorizations a JOIN custom_connector.connectors c ON c.workspace_id=a.workspace_id AND c.id=a.connector_id JOIN custom_connector.user_authorization_revisions r ON r.owner_user_id=a.owner_user_id AND r.workspace_id=a.workspace_id AND r.connector_id=a.connector_id AND r.revision=a.revision WHERE a.owner_user_id=$1 AND a.workspace_id=$2 AND a.connector_id=$3`, userID, workspaceID, connectorID))
}
func (r *PostgresRepository) SaveAuthorization(ctx context.Context, value authorizationRecord, expected uint64) (authorizationRecord, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return authorizationRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	revision := expected + 1
	var tag pgconn.CommandTag
	if expected == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO custom_connector.user_authorizations(owner_user_id,workspace_id,connector_id,configured,granted_scopes,expires_at,revision,updated_at) VALUES($1,$2,$3,true,$4,$5,1,$6) ON CONFLICT DO NOTHING`, value.OwnerUserID, value.WorkspaceID, value.ConnectorID, value.GrantedScopes, value.ExpiresAt, value.UpdatedAt)
	} else {
		tag, err = tx.Exec(ctx, `UPDATE custom_connector.user_authorizations SET refresh_started_at=NULL,configured=true,granted_scopes=$4,expires_at=$5,revision=$6,updated_at=$7 WHERE owner_user_id=$1 AND workspace_id=$2 AND connector_id=$3 AND revision=$8`, value.OwnerUserID, value.WorkspaceID, value.ConnectorID, value.GrantedScopes, value.ExpiresAt, revision, value.UpdatedAt, expected)
	}
	if err != nil {
		return authorizationRecord{}, err
	}
	if tag.RowsAffected() != 1 {
		return authorizationRecord{}, ErrRevisionConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO custom_connector.user_authorization_revisions(owner_user_id,workspace_id,connector_id,revision,configured,granted_scopes,expires_at,ciphertext,key_version,updated_at) VALUES($1,$2,$3,$4,true,$5,$6,$7,$8,$9)`, value.OwnerUserID, value.WorkspaceID, value.ConnectorID, revision, value.GrantedScopes, value.ExpiresAt, value.Token.Ciphertext, value.Token.KeyVersion, value.UpdatedAt)
	if err != nil {
		return authorizationRecord{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return authorizationRecord{}, err
	}
	return r.GetAuthorization(ctx, value.OwnerUserID, value.WorkspaceID, value.ConnectorID)
}
func (r *PostgresRepository) RevokeAuthorization(ctx context.Context, userID, workspaceID, connectorID string, expected uint64, at time.Time) (authorizationRecord, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return authorizationRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	revision := expected + 1
	tag, err := tx.Exec(ctx, `UPDATE custom_connector.user_authorizations SET refresh_started_at=NULL,configured=false,granted_scopes='{}',expires_at=NULL,revision=$4,updated_at=$5 WHERE owner_user_id=$1 AND workspace_id=$2 AND connector_id=$3 AND revision=$6`, userID, workspaceID, connectorID, revision, at, expected)
	if err != nil {
		return authorizationRecord{}, err
	}
	if tag.RowsAffected() != 1 {
		// 归还事务连接后再查询不存在与冲突，单连接池不能在持有事务时另取连接。
		if err = tx.Rollback(ctx); err != nil {
			return authorizationRecord{}, err
		}
		if _, getErr := r.GetAuthorization(ctx, userID, workspaceID, connectorID); errors.Is(getErr, ErrNotFound) {
			return authorizationRecord{}, ErrNotFound
		}
		return authorizationRecord{}, ErrRevisionConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO custom_connector.user_authorization_revisions(owner_user_id,workspace_id,connector_id,revision,configured,granted_scopes,expires_at,ciphertext,key_version,updated_at) VALUES($1,$2,$3,$4,false,'{}',NULL,NULL,NULL,$5)`, userID, workspaceID, connectorID, revision, at)
	if err != nil {
		return authorizationRecord{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE custom_connector.oauth_transactions SET consumed_at=$4 WHERE owner_user_id=$1 AND workspace_id=$2 AND connector_id=$3 AND consumed_at IS NULL`, userID, workspaceID, connectorID, at); err != nil {
		return authorizationRecord{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return authorizationRecord{}, err
	}
	return r.GetAuthorization(ctx, userID, workspaceID, connectorID)
}

var _ Repository = (*PostgresRepository)(nil)
