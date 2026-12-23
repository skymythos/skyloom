package enterpriseconnector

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
		body, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return err
		}
		if _, err = r.pool.Exec(ctx, string(body)); err != nil {
			return fmt.Errorf("migrate enterprise connector %s: %w", entry.Name(), err)
		}
	}
	return nil
}

func (r *PostgresRepository) CreateLoginChallenge(ctx context.Context, value loginChallengeRecord) error {
	if value.ID == "" || len(value.BrowserNonceHash) == 0 || len(value.OAuthStateHash) == 0 || value.State != LoginChallengePending || value.ExpiresAt.IsZero() {
		return ErrInvalid
	}
	_, err := r.pool.Exec(ctx, `INSERT INTO enterprise_connector.login_challenges
(id,browser_nonce_hash,oauth_state_hash,state,created_at,expires_at)
VALUES ($1,$2,$3,$4,$5,$6)`, value.ID, value.BrowserNonceHash, value.OAuthStateHash, value.State, value.CreatedAt, value.ExpiresAt)
	return err
}

func (r *PostgresRepository) GetLoginChallenge(ctx context.Context, id string) (loginChallengeRecord, error) {
	return scanLoginChallenge(r.pool.QueryRow(ctx, `SELECT `+loginChallengeColumns+` FROM enterprise_connector.login_challenges WHERE id=$1`, id))
}

func (r *PostgresRepository) FindLoginChallengeByOAuthStateHash(ctx context.Context, stateHash []byte) (loginChallengeRecord, error) {
	return scanLoginChallenge(r.pool.QueryRow(ctx, `SELECT `+loginChallengeColumns+` FROM enterprise_connector.login_challenges WHERE oauth_state_hash=$1`, stateHash))
}

func (r *PostgresRepository) AuthorizeLoginChallenge(ctx context.Context, id string, stateHash []byte, outcome loginChallengeOutcome, now time.Time) (loginChallengeRecord, error) {
	value, err := scanLoginChallenge(r.pool.QueryRow(ctx, `UPDATE enterprise_connector.login_challenges
SET state=$4,outcome_ciphertext=$5,outcome_key_version=$6,outcome_expires_at=$7,outcome_user_id=$8,outcome_return_to=$9,authorized_at=$10
WHERE id=$1 AND oauth_state_hash=$2 AND state=$3 AND expires_at>$10
RETURNING `+loginChallengeColumns, id, stateHash, LoginChallengePending, LoginChallengeAuthorized, outcome.Token.Ciphertext, outcome.Token.KeyVersion, outcome.ExpiresAt, outcome.UserID, outcome.ReturnTo, now))
	if errors.Is(err, ErrNotFound) {
		return loginChallengeRecord{}, ErrAuthorization
	}
	return value, err
}

func (r *PostgresRepository) CompleteLoginChallenge(ctx context.Context, id string, nonceHash []byte, now time.Time) (loginChallengeRecord, error) {
	value, err := scanLoginChallenge(r.pool.QueryRow(ctx, `UPDATE enterprise_connector.login_challenges
SET state=$4,completed_at=$5
WHERE id=$1 AND browser_nonce_hash=$2 AND state=$3 AND expires_at>$5
RETURNING `+loginChallengeColumns, id, nonceHash, LoginChallengeAuthorized, LoginChallengeCompleted, now))
	if errors.Is(err, ErrNotFound) {
		return loginChallengeRecord{}, ErrAuthorization
	}
	return value, err
}

func (r *PostgresRepository) CancelLoginChallenge(ctx context.Context, id string, nonceHash []byte, now time.Time) (loginChallengeRecord, error) {
	value, err := scanLoginChallenge(r.pool.QueryRow(ctx, `UPDATE enterprise_connector.login_challenges
SET state=$5,canceled_at=$6
WHERE id=$1 AND browser_nonce_hash=$2 AND state IN ($3,$4) AND expires_at>$6
RETURNING `+loginChallengeColumns, id, nonceHash, LoginChallengePending, LoginChallengeAuthorized, LoginChallengeCanceled, now))
	if errors.Is(err, ErrNotFound) {
		return loginChallengeRecord{}, ErrAuthorization
	}
	return value, err
}

func (r *PostgresRepository) CreateAuthorization(ctx context.Context, value authorizationTransaction) error {
	if value.OrganizationID == "" {
		value.OrganizationID = defaultOrganizationID
	}
	var proofHash []byte
	if len(value.BrowserProofHash) > 0 {
		proofHash = value.BrowserProofHash
	}
	_, err := r.pool.Exec(ctx, `INSERT INTO enterprise_connector.oauth_transactions
(id,organization_id,purpose,provider,provider_revision,state_hash,verifier_ciphertext,verifier_key_version,nonce,owner_user_id,workspace_id,browser_proof_hash,return_to,redirect_uri,created_at,expires_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),NULLIF($11,''),$12,$13,$14,$15,$16)`, value.ID, value.OrganizationID, value.Purpose, value.Provider, value.ProviderRevision, value.StateHash, value.Verifier.Ciphertext, value.Verifier.KeyVersion, value.Nonce, value.OwnerUserID, value.WorkspaceID, proofHash, value.ReturnTo, value.RedirectURI, value.CreatedAt, value.ExpiresAt)
	return err
}

func (r *PostgresRepository) ConsumeAuthorization(ctx context.Context, stateHash []byte, now time.Time) (authorizationTransaction, error) {
	row := r.pool.QueryRow(ctx, `UPDATE enterprise_connector.oauth_transactions SET consumed_at=$2
WHERE state_hash=$1 AND consumed_at IS NULL AND expires_at>$2
RETURNING id,organization_id::text,purpose,provider,provider_revision,state_hash,verifier_ciphertext,verifier_key_version,nonce,COALESCE(owner_user_id,''),COALESCE(workspace_id,''),browser_proof_hash,return_to,redirect_uri,created_at,expires_at,consumed_at`, stateHash, now)
	return scanAuthorization(row)
}

func (r *PostgresRepository) SaveConnection(ctx context.Context, connection ContentConnection, credential connectionCredential) error {
	if connection.ID == "" || credential.ConnectionID != connection.ID {
		return ErrInvalid
	}
	if connection.OrganizationID == "" {
		connection.OrganizationID = defaultOrganizationID
	}
	if connection.Revision == 0 {
		connection.Revision = 1
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `INSERT INTO enterprise_connector.content_connections
(id,organization_id,provider,workspace_id,owner_user_id,external_tenant_id,granted_scopes,status,expires_at,created_at,updated_at,revoked_at,revision,app_id,external_subject)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, connection.ID, connection.OrganizationID, connection.Provider, connection.WorkspaceID, connection.OwnerUserID, connection.ExternalTenantID, connection.GrantedScopes, connection.Status, connection.ExpiresAt, connection.CreatedAt, connection.UpdatedAt, connection.RevokedAt, connection.Revision, connection.AppID, connection.ExternalSubject)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO enterprise_connector.connection_credentials
(connection_id,ciphertext,key_version,expires_at,created_at,updated_at,generation,refresh_token_expires_at)
VALUES ($1,$2,$3,$4,$5,$5,1,$6)`, credential.ConnectionID, credential.Token.Ciphertext, credential.Token.KeyVersion, credential.ExpiresAt, connection.CreatedAt, credential.RefreshTokenExpiresAt)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const connectionColumns = `c.id,c.organization_id::text,c.provider,c.workspace_id,c.owner_user_id,c.external_tenant_id,c.granted_scopes,c.status,c.expires_at,c.created_at,c.updated_at,c.revoked_at,c.revision,c.app_id,c.external_subject,COALESCE(k.ciphertext,''),COALESCE(k.key_version,''),k.expires_at,COALESCE(k.generation,0),COALESCE(k.refresh_state,''),COALESCE(k.refresh_lease_id,''),k.refresh_deadline,k.refresh_retry_at,k.refresh_token_expires_at,clock_timestamp()`

func (r *PostgresRepository) GetConnection(ctx context.Context, id string) (ContentConnection, connectionCredential, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+connectionColumns+` FROM enterprise_connector.content_connections c LEFT JOIN enterprise_connector.connection_credentials k ON k.connection_id=c.id WHERE c.id=$1`, id)
	return scanConnection(row)
}

func (r *PostgresRepository) UpdateCredential(ctx context.Context, id string, credential connectionCredential, now time.Time) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE enterprise_connector.content_connections SET expires_at=$2,updated_at=$3 WHERE id=$1 AND status=$4`, id, credential.ExpiresAt, now, ConnectionActive)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	credentialTag, err := tx.Exec(ctx, `UPDATE enterprise_connector.connection_credentials SET ciphertext=$2,key_version=$3,expires_at=$4,updated_at=$5,generation=generation+1,refresh_state='',refresh_lease_id='',refresh_deadline=NULL,refresh_retry_at=NULL,refresh_token_expires_at=$6 WHERE connection_id=$1 AND refresh_state IN ('','retry')`, id, credential.Token.Ciphertext, credential.Token.KeyVersion, credential.ExpiresAt, now, credential.RefreshTokenExpiresAt)
	if err != nil {
		return err
	}
	if credentialTag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) ListConnections(ctx context.Context, workspaceID, ownerID string) ([]ContentConnection, error) {
	rows, err := r.pool.Query(ctx, `SELECT id,organization_id::text,provider,workspace_id,owner_user_id,external_tenant_id,granted_scopes,status,expires_at,created_at,updated_at,revoked_at,revision,app_id,external_subject FROM enterprise_connector.content_connections WHERE workspace_id=$1 AND owner_user_id=$2 ORDER BY created_at DESC,id`, workspaceID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []ContentConnection{}
	for rows.Next() {
		var value ContentConnection
		if err := rows.Scan(&value.ID, &value.OrganizationID, &value.Provider, &value.WorkspaceID, &value.OwnerUserID, &value.ExternalTenantID, &value.GrantedScopes, &value.Status, &value.ExpiresAt, &value.CreatedAt, &value.UpdatedAt, &value.RevokedAt, &value.Revision, &value.AppID, &value.ExternalSubject); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) RevokeConnection(ctx context.Context, id string, now time.Time) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE enterprise_connector.content_connections SET status=$2,revoked_at=$3,updated_at=$3,revision=revision+1 WHERE id=$1 AND status<>$2`, id, ConnectionRevoked, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err = tx.Exec(ctx, `DELETE FROM enterprise_connector.connection_credentials WHERE connection_id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) RecordSyncRun(ctx context.Context, run SyncRun) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO enterprise_connector.sync_runs
(id,connection_id,project_id,external_document_id,status,failure,started_at,finished_at)
VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8)`, run.ID, run.ConnectionID, run.ProjectID, run.DocumentID, run.Status, run.Failure, run.StartedAt, run.FinishedAt)
	return err
}

const providerConfigColumns = `c.organization_id::text,c.id,c.name,c.region,c.app_id,c.external_tenant_id,c.public_base_url,c.login_enabled,c.content_enabled,c.message_enabled,c.auto_provision,c.revision,c.updated_by,c.updated_at,COALESCE(s.ciphertext,''),COALESCE(s.key_version,''),COALESCE(s.secret_revision,0),c.lark_cli_enabled`

func (r *PostgresRepository) ListProviderConfigs(ctx context.Context, organizationID string) ([]providerConfigRecord, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+providerConfigColumns+` FROM enterprise_connector.provider_configs c LEFT JOIN enterprise_connector.provider_config_secrets s ON s.organization_id=c.organization_id AND s.provider_id=c.id WHERE ($1='' OR c.organization_id=$1::uuid) ORDER BY c.organization_id,c.id`, organizationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []providerConfigRecord{}
	for rows.Next() {
		value, scanErr := scanProviderConfig(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) GetProviderConfig(ctx context.Context, organizationID, id string) (providerConfigRecord, error) {
	return scanProviderConfig(r.pool.QueryRow(ctx, `SELECT `+providerConfigColumns+` FROM enterprise_connector.provider_configs c LEFT JOIN enterprise_connector.provider_config_secrets s ON s.organization_id=c.organization_id AND s.provider_id=c.id WHERE c.organization_id=$1 AND c.id=$2`, organizationID, id))
}

func (r *PostgresRepository) SaveProviderConfig(ctx context.Context, value providerConfigRecord, secret *tokenEnvelope, expected uint64) (providerConfigRecord, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return providerConfigRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockIMGeneration(ctx, tx, value.Config.OrganizationID); err != nil {
		return providerConfigRecord{}, err
	}
	revision := expected + 1
	var tag pgconn.CommandTag
	if expected == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO enterprise_connector.provider_configs
(organization_id,id,name,region,app_id,external_tenant_id,public_base_url,login_enabled,content_enabled,auto_provision,revision,updated_by,updated_at,message_enabled,lark_cli_enabled)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) ON CONFLICT (organization_id,id) DO NOTHING`, value.Config.OrganizationID, value.Config.ID, value.Config.Name, value.Config.Region, value.Config.AppID, value.Config.ExternalTenantID, value.Config.PublicBaseURL, value.Config.LoginEnabled, value.Config.ContentEnabled, value.Config.AutoProvision, revision, value.Config.UpdatedBy, value.Config.UpdatedAt, value.Config.MessageEnabled, value.Config.LarkCLIEnabled)
	} else {
		tag, err = tx.Exec(ctx, `UPDATE enterprise_connector.provider_configs SET name=$3,region=$4,app_id=$5,external_tenant_id=$6,public_base_url=$7,login_enabled=$8,content_enabled=$9,auto_provision=$10,revision=$11,updated_by=$12,updated_at=$13,message_enabled=$15,lark_cli_enabled=$16 WHERE organization_id=$1 AND id=$2 AND revision=$14`, value.Config.OrganizationID, value.Config.ID, value.Config.Name, value.Config.Region, value.Config.AppID, value.Config.ExternalTenantID, value.Config.PublicBaseURL, value.Config.LoginEnabled, value.Config.ContentEnabled, value.Config.AutoProvision, revision, value.Config.UpdatedBy, value.Config.UpdatedAt, expected, value.Config.MessageEnabled, value.Config.LarkCLIEnabled)
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if pgErr.ConstraintName == "im_application_claims_pkey" {
				_ = tx.Rollback(ctx)
				return providerConfigRecord{}, r.resolveIMClaimConflict(ctx, value.Config.ID, value.Config.AppID)
			}
			return providerConfigRecord{}, ErrRevisionConflict
		}
		return providerConfigRecord{}, err
	}
	if tag.RowsAffected() == 0 {
		return providerConfigRecord{}, ErrRevisionConflict
	}
	if secret != nil {
		_, err = tx.Exec(ctx, `INSERT INTO enterprise_connector.provider_config_secrets(organization_id,provider_id,ciphertext,key_version,secret_revision,updated_at) VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (organization_id,provider_id) DO UPDATE SET ciphertext=EXCLUDED.ciphertext,key_version=EXCLUDED.key_version,secret_revision=EXCLUDED.secret_revision,updated_at=EXCLUDED.updated_at`, value.Config.OrganizationID, value.Config.ID, secret.Ciphertext, secret.KeyVersion, revision, value.Config.UpdatedAt)
		if err != nil {
			return providerConfigRecord{}, err
		}
	}
	stored, err := scanProviderConfig(tx.QueryRow(ctx, `SELECT `+providerConfigColumns+` FROM enterprise_connector.provider_configs c LEFT JOIN enterprise_connector.provider_config_secrets s ON s.organization_id=c.organization_id AND s.provider_id=c.id WHERE c.organization_id=$1 AND c.id=$2`, value.Config.OrganizationID, value.Config.ID))
	if err != nil {
		return providerConfigRecord{}, err
	}
	if err = advanceIMGeneration(ctx, tx, value.Config.OrganizationID); err != nil {
		return providerConfigRecord{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return providerConfigRecord{}, err
	}
	return stored, nil
}

const organizationIMPolicyColumns = `organization_id::text,active_provider,im_disabled,revision,updated_by,updated_at`

func scanOrganizationIMPolicy(row pgx.Row) (OrganizationIMPolicy, error) {
	var value OrganizationIMPolicy
	err := row.Scan(&value.OrganizationID, &value.ActiveProvider, &value.Disabled, &value.Revision, &value.UpdatedBy, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return value, err
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (r *PostgresRepository) GetOrganizationIMPolicy(ctx context.Context, organizationID string) (OrganizationIMPolicy, error) {
	return scanOrganizationIMPolicy(r.pool.QueryRow(ctx, `SELECT `+organizationIMPolicyColumns+` FROM enterprise_connector.organization_im_policies WHERE organization_id=$1`, organizationID))
}

func (r *PostgresRepository) SaveOrganizationIMPolicy(ctx context.Context, value OrganizationIMPolicy, expected uint64) (OrganizationIMPolicy, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return OrganizationIMPolicy{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockIMGeneration(ctx, tx, value.OrganizationID); err != nil {
		return OrganizationIMPolicy{}, err
	}
	revision := expected + 1
	var row pgx.Row
	if expected == 0 {
		row = tx.QueryRow(ctx, `INSERT INTO enterprise_connector.organization_im_policies(organization_id,active_provider,im_disabled,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(organization_id) DO NOTHING RETURNING `+organizationIMPolicyColumns, value.OrganizationID, value.ActiveProvider, value.Disabled, revision, value.UpdatedBy, value.UpdatedAt)
	} else {
		row = tx.QueryRow(ctx, `UPDATE enterprise_connector.organization_im_policies SET active_provider=$2,im_disabled=$3,revision=$4,updated_by=$5,updated_at=$6 WHERE organization_id=$1 AND revision=$7 RETURNING `+organizationIMPolicyColumns, value.OrganizationID, value.ActiveProvider, value.Disabled, revision, value.UpdatedBy, value.UpdatedAt, expected)
	}
	stored, err := scanOrganizationIMPolicy(row)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return OrganizationIMPolicy{}, ErrRevisionConflict
		}
		return OrganizationIMPolicy{}, err
	}
	if err = advanceIMGeneration(ctx, tx, value.OrganizationID); err != nil {
		return OrganizationIMPolicy{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return OrganizationIMPolicy{}, err
	}
	return stored, nil
}

func (r *PostgresRepository) GetOrganizationIMSnapshot(ctx context.Context, organizationID string) (OrganizationIMSnapshot, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return OrganizationIMSnapshot{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	snapshot, err := loadIMSnapshot(ctx, tx, organizationID)
	if err != nil {
		return OrganizationIMSnapshot{}, err
	}
	return snapshot, nil
}

// lockIMGeneration 用组织的代次行锁串行化所有会改变生效接入语义的写入：
// 写入方先拿锁，再改策略/配置，最后在同一事务里重算 scope_key 并递增代次，
// 因此并发保存不会各自基于旧键判断而漏增或重复增。
func lockIMGeneration(ctx context.Context, tx pgx.Tx, organizationID string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO enterprise_connector.organization_im_generations(organization_id) VALUES ($1) ON CONFLICT (organization_id) DO NOTHING`, organizationID); err != nil {
		return err
	}
	var locked string
	return tx.QueryRow(ctx, `SELECT organization_id::text FROM enterprise_connector.organization_im_generations WHERE organization_id=$1 FOR UPDATE`, organizationID).Scan(&locked)
}

// advanceIMGeneration 在已持锁的事务内重算生效键；键变化才 +1。
func advanceIMGeneration(ctx context.Context, tx pgx.Tx, organizationID string) error {
	snapshot, err := loadIMSnapshot(ctx, tx, organizationID)
	if err != nil {
		return err
	}
	key := effectiveIMScopeKey(snapshot.Policy, snapshot.ActiveConfig)
	_, err = tx.Exec(ctx, `UPDATE enterprise_connector.organization_im_generations SET generation=generation+1,scope_key=$2,updated_at=now() WHERE organization_id=$1 AND scope_key<>$2`, organizationID, key)
	return err
}

func loadIMSnapshot(ctx context.Context, q rowQuerier, organizationID string) (OrganizationIMSnapshot, error) {
	var snapshot OrganizationIMSnapshot
	policy, err := scanOrganizationIMPolicy(q.QueryRow(ctx, `SELECT `+organizationIMPolicyColumns+` FROM enterprise_connector.organization_im_policies WHERE organization_id=$1`, organizationID))
	switch {
	case err == nil:
		snapshot.Policy = &policy
	case !errors.Is(err, ErrNotFound):
		return OrganizationIMSnapshot{}, err
	}
	if snapshot.Policy != nil && strings.TrimSpace(snapshot.Policy.ActiveProvider) != "" {
		config, configErr := scanProviderConfig(q.QueryRow(ctx, `SELECT `+providerConfigColumns+` FROM enterprise_connector.provider_configs c LEFT JOIN enterprise_connector.provider_config_secrets s ON s.organization_id=c.organization_id AND s.provider_id=c.id WHERE c.organization_id=$1 AND c.id=$2`, organizationID, snapshot.Policy.ActiveProvider))
		switch {
		case configErr == nil:
			snapshot.ActiveConfig = &config
		case !errors.Is(configErr, ErrNotFound):
			return OrganizationIMSnapshot{}, configErr
		}
	}
	err = q.QueryRow(ctx, `SELECT generation FROM enterprise_connector.organization_im_generations WHERE organization_id=$1`, organizationID).Scan(&snapshot.Generation)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return OrganizationIMSnapshot{}, err
	}
	return snapshot, nil
}

type scanner interface{ Scan(...any) error }

const loginChallengeColumns = `id,browser_nonce_hash,oauth_state_hash,outcome_ciphertext,outcome_key_version,COALESCE(outcome_expires_at,'epoch'::timestamptz),COALESCE(outcome_user_id,''),COALESCE(outcome_return_to,''),state,created_at,expires_at,authorized_at,canceled_at,completed_at`

func scanLoginChallenge(row scanner) (loginChallengeRecord, error) {
	var value loginChallengeRecord
	if err := row.Scan(&value.ID, &value.BrowserNonceHash, &value.OAuthStateHash, &value.Outcome.Token.Ciphertext, &value.Outcome.Token.KeyVersion, &value.Outcome.ExpiresAt, &value.Outcome.UserID, &value.Outcome.ReturnTo, &value.State, &value.CreatedAt, &value.ExpiresAt, &value.AuthorizedAt, &value.CanceledAt, &value.CompletedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return loginChallengeRecord{}, ErrNotFound
		}
		return loginChallengeRecord{}, err
	}
	return value, nil
}

func scanAuthorization(row scanner) (authorizationTransaction, error) {
	var value authorizationTransaction
	if err := row.Scan(&value.ID, &value.OrganizationID, &value.Purpose, &value.Provider, &value.ProviderRevision, &value.StateHash, &value.Verifier.Ciphertext, &value.Verifier.KeyVersion, &value.Nonce, &value.OwnerUserID, &value.WorkspaceID, &value.BrowserProofHash, &value.ReturnTo, &value.RedirectURI, &value.CreatedAt, &value.ExpiresAt, &value.ConsumedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return authorizationTransaction{}, ErrAuthorizationExpired
		}
		return authorizationTransaction{}, err
	}
	return value, nil
}
func scanProviderConfig(row scanner) (providerConfigRecord, error) {
	var value providerConfigRecord
	if err := row.Scan(&value.Config.OrganizationID, &value.Config.ID, &value.Config.Name, &value.Config.Region, &value.Config.AppID, &value.Config.ExternalTenantID, &value.Config.PublicBaseURL, &value.Config.LoginEnabled, &value.Config.ContentEnabled, &value.Config.MessageEnabled, &value.Config.AutoProvision, &value.Config.Revision, &value.Config.UpdatedBy, &value.Config.UpdatedAt, &value.Secret.Ciphertext, &value.Secret.KeyVersion, &value.SecretRevision, &value.Config.LarkCLIEnabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return providerConfigRecord{}, ErrNotFound
		}
		return providerConfigRecord{}, err
	}
	value.Config = providerCallbacks(value.Config)
	value.Config.SecretConfigured = value.Secret.Ciphertext != "" && value.Secret.KeyVersion != ""
	return value, nil
}
func scanConnection(row scanner) (ContentConnection, connectionCredential, error) {
	var value ContentConnection
	var credential connectionCredential
	if err := row.Scan(&value.ID, &value.OrganizationID, &value.Provider, &value.WorkspaceID, &value.OwnerUserID, &value.ExternalTenantID, &value.GrantedScopes, &value.Status, &value.ExpiresAt, &value.CreatedAt, &value.UpdatedAt, &value.RevokedAt, &value.Revision, &value.AppID, &value.ExternalSubject, &credential.Token.Ciphertext, &credential.Token.KeyVersion, &credential.ExpiresAt, &credential.Generation, &credential.RefreshState, &credential.RefreshLeaseID, &credential.RefreshDeadline, &credential.RefreshRetryAt, &credential.RefreshTokenExpiresAt, &credential.ObservedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ContentConnection{}, connectionCredential{}, ErrNotFound
		}
		return ContentConnection{}, connectionCredential{}, err
	}
	credential.ConnectionID = value.ID
	return value, credential, nil
}

var _ Repository = (*PostgresRepository)(nil)
var _ LoginChallengeRepository = (*PostgresRepository)(nil)

var _ = time.Time{}
