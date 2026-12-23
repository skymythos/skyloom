package llmgateway

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_llm_gateway.sql
var gatewayMigration string

//go:embed migrations/002_platform_llm_credential.sql
var platformCredentialMigration string

//go:embed migrations/003_platform_agent_model.sql
var platformAgentModelMigration string

//go:embed migrations/004_single_gateway.sql
var singleGatewayMigration string

//go:embed migrations/005_workspace_llm_credential.sql
var workspaceCredentialMigration string

//go:embed migrations/006_gateway_kind.sql
var gatewayKindMigration string

//go:embed migrations/007_embedding_model_id.sql
var embeddingModelIDMigration string

//go:embed migrations/008_developer_agent_cli_profile.sql
var developerAgentCLIProfileMigration string

//go:embed migrations/009_user_credential_revisions.sql
var userCredentialRevisionsMigration string

//go:embed migrations/010_user_credential_revocation.sql
var userCredentialRevocationMigration string

//go:embed migrations/011_developer_cli_disabled_binding.sql
var developerCLIDisabledBindingMigration string

//go:embed migrations/012_embedding_source_header.sql
var embeddingSourceHeaderMigration string

//go:embed migrations/013_multiple_llm_gateways.sql
var multipleLLMGatewaysMigration string

//go:embed migrations/014_gateway_tombstones.sql
var gatewayTombstonesMigration string

//go:embed migrations/015_key_management.sql
var keyManagementMigration string

//go:embed migrations/016_apigo_key_management.sql
var apiGoKeyManagementMigration string

//go:embed migrations/017_apigo_fixed_member.sql
var apiGoFixedMemberMigration string

//go:embed migrations/018_personal_provider_gateway.sql
var personalProviderGatewayMigration string

//go:embed migrations/019_embedding_source_gateway_id.sql
var embeddingSourceGatewayIDMigration string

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
	if _, err := r.query.Exec(ctx, gatewayMigration); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, platformCredentialMigration); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, platformAgentModelMigration); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, singleGatewayMigration); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, workspaceCredentialMigration); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, gatewayKindMigration); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, embeddingModelIDMigration); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, developerAgentCLIProfileMigration); err != nil {
		return err
	}
	_, err := r.query.Exec(ctx, userCredentialRevisionsMigration+"\n"+userCredentialRevocationMigration+"\n"+developerCLIDisabledBindingMigration+"\n"+embeddingSourceHeaderMigration+"\n"+multipleLLMGatewaysMigration+"\n"+gatewayTombstonesMigration+"\n"+keyManagementMigration+"\n"+apiGoKeyManagementMigration+"\n"+apiGoFixedMemberMigration+"\n"+personalProviderGatewayMigration+"\n"+embeddingSourceGatewayIDMigration)
	return err
}
func (r *PostgresRepository) ListGateways(ctx context.Context) ([]Gateway, error) {
	rows, err := r.query.Query(ctx, "SELECT id,kind,name,base_url,protocols,models,revision,source,enabled,catalog_type,source_gateway_id FROM llm_gateways WHERE singleton IS TRUE AND deleted_at IS NULL ORDER BY kind,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Gateway{}
	for rows.Next() {
		g, err := scanGateway(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, g)
	}
	return values, rows.Err()
}

type rowScanner interface{ Scan(...any) error }

func scanGateway(row rowScanner) (Gateway, error) {
	var g Gateway
	var protocols, models []byte
	var enabled bool
	err := row.Scan(&g.ID, &g.Kind, &g.Name, &g.BaseURL, &protocols, &models, &g.Revision, &g.Source, &enabled, &g.CatalogType, &g.SourceGatewayID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Gateway{}, ErrNotFound
	}
	if err != nil {
		return Gateway{}, err
	}
	if err = json.Unmarshal(protocols, &g.Protocols); err != nil {
		return Gateway{}, err
	}
	if err = json.Unmarshal(models, &g.Models); err != nil {
		return Gateway{}, err
	}
	g.Enabled = &enabled
	return normalizeGateway(g)
}
func (r *PostgresRepository) GetGateway(ctx context.Context, id string) (Gateway, error) {
	return scanGateway(r.query.QueryRow(ctx, "SELECT id,kind,name,base_url,protocols,models,revision,source,enabled,catalog_type,source_gateway_id FROM llm_gateways WHERE id=$1 AND singleton IS TRUE AND deleted_at IS NULL", id))
}
func (r *PostgresRepository) SaveGateway(ctx context.Context, g Gateway, expected uint64) (Gateway, error) {
	if err := validatePersonalProviderGatewayWrite(g, expected); err != nil {
		return Gateway{}, err
	}
	if g.Source == "" {
		g.Source = GatewaySourceCustom
	}
	models, err := json.Marshal(g.Models)
	if err != nil {
		return Gateway{}, err
	}
	protocols, err := json.Marshal(g.Protocols)
	if err != nil {
		return Gateway{}, err
	}
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, "INSERT INTO llm_gateways(id,kind,name,base_url,protocols,models,revision,source,enabled,catalog_type,source_gateway_id) VALUES($1,$2,$3,$4,$5,$6,1,$7,$8,$9,$10) ON CONFLICT(id) DO NOTHING RETURNING id,kind,name,base_url,protocols,models,revision,source,enabled,catalog_type,source_gateway_id", g.ID, g.Kind, g.Name, g.BaseURL, protocols, models, g.Source, gatewayEnabled(g), g.CatalogType, g.SourceGatewayID)
	} else {
		row = r.query.QueryRow(ctx, "UPDATE llm_gateways SET name=$2,base_url=$3,protocols=$4,models=$5,enabled=$9,catalog_type=COALESCE(NULLIF($10,''),catalog_type),source_gateway_id=$11,revision=revision+1,updated_at=now() WHERE id=$1 AND kind=$6 AND source=$8 AND revision=$7 AND singleton IS TRUE AND deleted_at IS NULL RETURNING id,kind,name,base_url,protocols,models,revision,source,enabled,catalog_type,source_gateway_id", g.ID, g.Name, g.BaseURL, protocols, models, g.Kind, expected, g.Source, gatewayEnabled(g), g.CatalogType, g.SourceGatewayID)
	}
	saved, err := scanGateway(row)
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) && postgresError.Code == "23505" && (postgresError.ConstraintName == "llm_gateways_singleton_unique" || postgresError.ConstraintName == "llm_gateways_kind_singleton_unique" || postgresError.ConstraintName == "llm_gateways_source_singleton_unique" || postgresError.ConstraintName == "llm_gateways_embedding_source_unique") {
		return Gateway{}, ErrGatewayAlreadyConfigured
	}
	if errors.Is(err, ErrNotFound) {
		return Gateway{}, ErrRevisionConflict
	}
	return saved, err
}

func scanCredential(row rowScanner) (encryptedCredential, error) {
	var c encryptedCredential
	err := row.Scan(&c.UserID, &c.GatewayID, &c.Ciphertext, &c.WrappedDEK, &c.KeyVersion, &c.Configured, &c.Revision, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return encryptedCredential{}, ErrNotFound
	}
	return c, err
}

const credentialColumns = "user_id,gateway_id,COALESCE(ciphertext,''),COALESCE(wrapped_dek,''),COALESCE(key_version,''),configured,revision,updated_at"

func (r *PostgresRepository) ListCredentials(ctx context.Context, userID string) ([]encryptedCredential, error) {
	rows, err := r.query.Query(ctx, "SELECT "+credentialColumns+" FROM user_llm_credentials WHERE user_id=$1 ORDER BY gateway_id", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []encryptedCredential{}
	for rows.Next() {
		c, err := scanCredential(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, c)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) GetCredential(ctx context.Context, userID, gatewayID string) (encryptedCredential, error) {
	return scanCredential(r.query.QueryRow(ctx, "SELECT "+credentialColumns+" FROM user_llm_credentials WHERE user_id=$1 AND gateway_id=$2", userID, gatewayID))
}
func (r *PostgresRepository) SaveCredential(ctx context.Context, c encryptedCredential, expected uint64) (encryptedCredential, error) {
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, saveCredentialRevision("INSERT INTO user_llm_credentials(user_id,gateway_id,ciphertext,wrapped_dek,key_version,configured,revision,updated_at) VALUES($1,$2,$3,$4,$5,true,1,$6) ON CONFLICT(user_id,gateway_id) DO NOTHING"), c.UserID, c.GatewayID, c.Ciphertext, c.WrappedDEK, c.KeyVersion, c.UpdatedAt)
	} else {
		row = r.query.QueryRow(ctx, saveCredentialRevision("UPDATE user_llm_credentials SET ciphertext=$3,wrapped_dek=$4,key_version=$5,configured=true,revision=revision+1,updated_at=$6 WHERE user_id=$1 AND gateway_id=$2 AND revision=$7"), c.UserID, c.GatewayID, c.Ciphertext, c.WrappedDEK, c.KeyVersion, c.UpdatedAt, expected)
	}
	saved, err := scanCredential(row)
	if errors.Is(err, ErrNotFound) {
		return encryptedCredential{}, ErrRevisionConflict
	}
	return saved, err
}
func (r *PostgresRepository) DeleteCredential(ctx context.Context, userID, gatewayID string, expected uint64, now time.Time) (encryptedCredential, error) {
	row := r.query.QueryRow(ctx, saveCredentialRevision("UPDATE user_llm_credentials SET ciphertext=NULL,wrapped_dek=NULL,key_version=NULL,configured=false,revision=revision+1,updated_at=$4 WHERE user_id=$1 AND gateway_id=$2 AND revision=$3"), userID, gatewayID, expected, now)
	saved, err := scanCredential(row)
	if errors.Is(err, ErrNotFound) {
		if _, getErr := r.GetCredential(ctx, userID, gatewayID); errors.Is(getErr, ErrNotFound) {
			return encryptedCredential{}, ErrNotFound
		}
		return encryptedCredential{}, ErrRevisionConflict
	}
	return saved, err
}

const platformCredentialColumns = "gateway_id,COALESCE(ciphertext,''),COALESCE(wrapped_dek,''),COALESCE(key_version,''),configured,revision,updated_at,auth_mode,header_key"
const qualifiedPlatformColumns = "r.gateway_id,COALESCE(r.ciphertext,''),COALESCE(r.wrapped_dek,''),COALESCE(r.key_version,''),r.configured,r.revision,r.updated_at,r.auth_mode,r.header_key"

func scanPlatformCredential(row rowScanner) (encryptedPlatformCredential, error) {
	var value encryptedPlatformCredential
	err := row.Scan(&value.GatewayID, &value.Ciphertext, &value.WrappedDEK, &value.KeyVersion, &value.Configured, &value.Revision, &value.UpdatedAt, &value.AuthMode, &value.HeaderKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return encryptedPlatformCredential{}, ErrNotFound
	}
	return value, err
}
func (r *PostgresRepository) ListPlatformCredentials(ctx context.Context) ([]encryptedPlatformCredential, error) {
	rows, err := r.query.Query(ctx, "SELECT "+qualifiedPlatformColumns+" FROM platform_llm_credentials c JOIN platform_llm_credential_revisions r ON r.gateway_id=c.gateway_id AND r.revision=c.revision ORDER BY c.gateway_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []encryptedPlatformCredential{}
	for rows.Next() {
		value, scanErr := scanPlatformCredential(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) GetPlatformCredential(ctx context.Context, gatewayID string, revision uint64) (encryptedPlatformCredential, error) {
	if revision == 0 {
		return scanPlatformCredential(r.query.QueryRow(ctx, "SELECT "+qualifiedPlatformColumns+" FROM platform_llm_credentials c JOIN platform_llm_credential_revisions r ON r.gateway_id=c.gateway_id AND r.revision=c.revision WHERE c.gateway_id=$1", gatewayID))
	}
	return scanPlatformCredential(r.query.QueryRow(ctx, "SELECT "+platformCredentialColumns+" FROM platform_llm_credential_revisions WHERE gateway_id=$1 AND revision=$2 AND configured=true AND NOT EXISTS (SELECT 1 FROM platform_llm_credential_revisions revoked WHERE revoked.gateway_id=$1 AND revoked.revision>$2 AND NOT revoked.configured)", gatewayID, revision))
}
func (r *PostgresRepository) SavePlatformCredential(ctx context.Context, value encryptedPlatformCredential, expected uint64) (encryptedPlatformCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return encryptedPlatformCredential{}, err
	}
	defer tx.Rollback(ctx)
	value, err = savePlatformCredentialInTransaction(ctx, tx, value, expected)
	if err != nil {
		return encryptedPlatformCredential{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return encryptedPlatformCredential{}, err
	}
	return value, nil
}
func savePlatformCredentialInTransaction(ctx context.Context, tx pgx.Tx, value encryptedPlatformCredential, expected uint64) (encryptedPlatformCredential, error) {
	var err error
	var current uint64
	lockErr := tx.QueryRow(ctx, "SELECT revision FROM platform_llm_credentials WHERE gateway_id=$1 FOR UPDATE", value.GatewayID).Scan(&current)
	if expected == 0 && errors.Is(lockErr, pgx.ErrNoRows) {
		tag, insertErr := tx.Exec(ctx, "INSERT INTO platform_llm_credentials(gateway_id,configured,revision,updated_at) VALUES($1,true,1,$2) ON CONFLICT DO NOTHING", value.GatewayID, value.UpdatedAt)
		if insertErr != nil {
			return encryptedPlatformCredential{}, insertErr
		}
		if tag.RowsAffected() != 1 {
			return encryptedPlatformCredential{}, ErrRevisionConflict
		}
	} else if lockErr != nil {
		return encryptedPlatformCredential{}, lockErr
	} else if current != expected {
		return encryptedPlatformCredential{}, ErrRevisionConflict
	}
	value.Revision = expected + 1
	if _, err = tx.Exec(ctx, "INSERT INTO platform_llm_credential_revisions(gateway_id,revision,ciphertext,wrapped_dek,key_version,configured,updated_at,auth_mode,header_key) VALUES($1,$2,$3,$4,$5,true,$6,$7,$8)", value.GatewayID, value.Revision, value.Ciphertext, value.WrappedDEK, value.KeyVersion, value.UpdatedAt, credentialAuthMode(value), value.HeaderKey); err != nil {
		return encryptedPlatformCredential{}, err
	}
	if err = advancePlatformCredential(ctx, tx, value, expected); err != nil {
		return encryptedPlatformCredential{}, err
	}

	return value, nil
}

func (r *PostgresRepository) DeletePlatformCredential(ctx context.Context, gatewayID string, expected uint64, now time.Time) (encryptedPlatformCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return encryptedPlatformCredential{}, err
	}
	defer tx.Rollback(ctx)
	var current uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM platform_llm_credentials WHERE gateway_id=$1 FOR UPDATE", gatewayID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return encryptedPlatformCredential{}, ErrNotFound
	} else if err != nil {
		return encryptedPlatformCredential{}, err
	}
	if current != expected {
		return encryptedPlatformCredential{}, ErrRevisionConflict
	}
	revision := expected + 1
	if _, err = tx.Exec(ctx, "INSERT INTO platform_llm_credential_revisions(gateway_id,revision,configured,updated_at) VALUES($1,$2,false,$3)", gatewayID, revision, now); err != nil {
		return encryptedPlatformCredential{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE platform_llm_credentials SET configured=false,revision=$2,updated_at=$3 WHERE gateway_id=$1", gatewayID, revision, now); err != nil {
		return encryptedPlatformCredential{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return encryptedPlatformCredential{}, err
	}
	return encryptedPlatformCredential{GatewayID: gatewayID, Configured: false, Revision: revision, UpdatedAt: now}, nil
}

const workspaceCredentialColumns = "workspace_id,gateway_id,COALESCE(ciphertext,''),COALESCE(wrapped_dek,''),COALESCE(key_version,''),configured,revision,updated_at"
const qualifiedWorkspaceCredentialColumns = "r.workspace_id,r.gateway_id,COALESCE(r.ciphertext,''),COALESCE(r.wrapped_dek,''),COALESCE(r.key_version,''),r.configured,r.revision,r.updated_at"

func scanWorkspaceCredential(row rowScanner) (encryptedWorkspaceCredential, error) {
	var value encryptedWorkspaceCredential
	if err := row.Scan(&value.WorkspaceID, &value.GatewayID, &value.Ciphertext, &value.WrappedDEK, &value.KeyVersion, &value.Configured, &value.Revision, &value.UpdatedAt); errors.Is(err, pgx.ErrNoRows) {
		return encryptedWorkspaceCredential{}, ErrNotFound
	} else if err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	return value, nil
}

func (r *PostgresRepository) ListWorkspaceCredentials(ctx context.Context, workspaceID string) ([]encryptedWorkspaceCredential, error) {
	rows, err := r.query.Query(ctx, "SELECT "+qualifiedWorkspaceCredentialColumns+" FROM workspace_llm_credentials c JOIN workspace_llm_credential_revisions r ON r.workspace_id=c.workspace_id AND r.gateway_id=c.gateway_id AND r.revision=c.revision WHERE c.workspace_id=$1 ORDER BY c.gateway_id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []encryptedWorkspaceCredential{}
	for rows.Next() {
		value, scanErr := scanWorkspaceCredential(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) GetWorkspaceCredential(ctx context.Context, workspaceID, gatewayID string, revision uint64) (encryptedWorkspaceCredential, error) {
	if revision == 0 {
		return scanWorkspaceCredential(r.query.QueryRow(ctx, "SELECT "+qualifiedWorkspaceCredentialColumns+" FROM workspace_llm_credentials c JOIN workspace_llm_credential_revisions r ON r.workspace_id=c.workspace_id AND r.gateway_id=c.gateway_id AND r.revision=c.revision WHERE c.workspace_id=$1 AND c.gateway_id=$2", workspaceID, gatewayID))
	}
	return scanWorkspaceCredential(r.query.QueryRow(ctx, "SELECT "+workspaceCredentialColumns+" FROM workspace_llm_credential_revisions WHERE workspace_id=$1 AND gateway_id=$2 AND revision=$3 AND configured=true AND NOT EXISTS (SELECT 1 FROM workspace_llm_credential_revisions revoked WHERE revoked.workspace_id=$1 AND revoked.gateway_id=$2 AND revoked.revision>$3 AND NOT revoked.configured)", workspaceID, gatewayID, revision))
}

func (r *PostgresRepository) SaveWorkspaceCredential(ctx context.Context, value encryptedWorkspaceCredential, expected uint64) (encryptedWorkspaceCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	defer tx.Rollback(ctx)
	var current uint64
	lockErr := tx.QueryRow(ctx, "SELECT revision FROM workspace_llm_credentials WHERE workspace_id=$1 AND gateway_id=$2 FOR UPDATE", value.WorkspaceID, value.GatewayID).Scan(&current)
	if errors.Is(lockErr, pgx.ErrNoRows) && expected == 0 {
		tag, insertErr := tx.Exec(ctx, "INSERT INTO workspace_llm_credentials(workspace_id,gateway_id,configured,revision,updated_at) VALUES($1,$2,true,1,$3) ON CONFLICT DO NOTHING", value.WorkspaceID, value.GatewayID, value.UpdatedAt)
		if insertErr != nil {
			return encryptedWorkspaceCredential{}, insertErr
		}
		if tag.RowsAffected() != 1 {
			return encryptedWorkspaceCredential{}, ErrRevisionConflict
		}
	} else if lockErr != nil {
		return encryptedWorkspaceCredential{}, lockErr
	} else if current != expected {
		return encryptedWorkspaceCredential{}, ErrRevisionConflict
	}
	if _, err = tx.Exec(ctx, "INSERT INTO workspace_llm_credential_revisions(workspace_id,gateway_id,revision,ciphertext,wrapped_dek,key_version,configured,updated_at) VALUES($1,$2,$3,$4,$5,$6,true,$7)", value.WorkspaceID, value.GatewayID, value.Revision, value.Ciphertext, value.WrappedDEK, value.KeyVersion, value.UpdatedAt); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	if expected > 0 {
		tag, updateErr := tx.Exec(ctx, "UPDATE workspace_llm_credentials SET configured=true,revision=$3,updated_at=$4 WHERE workspace_id=$1 AND gateway_id=$2 AND revision=$5", value.WorkspaceID, value.GatewayID, value.Revision, value.UpdatedAt, expected)
		if updateErr != nil {
			return encryptedWorkspaceCredential{}, updateErr
		}
		if tag.RowsAffected() != 1 {
			return encryptedWorkspaceCredential{}, ErrRevisionConflict
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	return value, nil
}

func (r *PostgresRepository) DeleteWorkspaceCredential(ctx context.Context, workspaceID, gatewayID string, expected uint64, now time.Time) (encryptedWorkspaceCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	defer tx.Rollback(ctx)
	var current uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM workspace_llm_credentials WHERE workspace_id=$1 AND gateway_id=$2 FOR UPDATE", workspaceID, gatewayID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return encryptedWorkspaceCredential{}, ErrNotFound
	} else if err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	if current != expected {
		return encryptedWorkspaceCredential{}, ErrRevisionConflict
	}
	revision := expected + 1
	if _, err = tx.Exec(ctx, "INSERT INTO workspace_llm_credential_revisions(workspace_id,gateway_id,revision,configured,updated_at) VALUES($1,$2,$3,false,$4)", workspaceID, gatewayID, revision, now); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE workspace_llm_credentials SET configured=false,revision=$3,updated_at=$4 WHERE workspace_id=$1 AND gateway_id=$2", workspaceID, gatewayID, revision, now); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return encryptedWorkspaceCredential{}, err
	}
	return encryptedWorkspaceCredential{WorkspaceID: workspaceID, GatewayID: gatewayID, Configured: false, Revision: revision, UpdatedAt: now}, nil
}

func scanPlatformAgentModel(row rowScanner) (PlatformAgentModelSelection, error) {
	var value PlatformAgentModelSelection
	if err := row.Scan(&value.GatewayID, &value.Model, &value.Revision, &value.UpdatedBy, &value.UpdatedAt); errors.Is(err, pgx.ErrNoRows) {
		return PlatformAgentModelSelection{}, ErrNotFound
	} else if err != nil {
		return PlatformAgentModelSelection{}, err
	}
	return value, nil
}

func (r *PostgresRepository) GetPlatformAgentModel(ctx context.Context) (PlatformAgentModelSelection, error) {
	return scanPlatformAgentModel(r.query.QueryRow(ctx, "SELECT gateway_id,model,revision,updated_by::text,updated_at FROM platform_agent_model_selection WHERE singleton=true"))
}

func (r *PostgresRepository) SavePlatformAgentModel(ctx context.Context, value PlatformAgentModelSelection, expected uint64) (PlatformAgentModelSelection, error) {
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, "INSERT INTO platform_agent_model_selection(singleton,gateway_id,model,revision,updated_by,updated_at) VALUES(true,$1,$2,1,$3,$4) ON CONFLICT(singleton) DO NOTHING RETURNING gateway_id,model,revision,updated_by::text,updated_at", value.GatewayID, value.Model, value.UpdatedBy, value.UpdatedAt)
	} else {
		row = r.query.QueryRow(ctx, "UPDATE platform_agent_model_selection SET gateway_id=$1,model=$2,revision=revision+1,updated_by=$3,updated_at=$4 WHERE singleton=true AND revision=$5 RETURNING gateway_id,model,revision,updated_by::text,updated_at", value.GatewayID, value.Model, value.UpdatedBy, value.UpdatedAt, expected)
	}
	saved, err := scanPlatformAgentModel(row)
	if errors.Is(err, ErrNotFound) {
		return PlatformAgentModelSelection{}, ErrRevisionConflict
	}
	return saved, err
}

func scanDeveloperAgentCLIProfile(row rowScanner) (DeveloperAgentCLIProfile, error) {
	var value DeveloperAgentCLIProfile
	if err := row.Scan(&value.CLIID, &value.Enabled, &value.GatewayID, &value.Model, &value.Revision, &value.UpdatedBy, &value.UpdatedAt); errors.Is(err, pgx.ErrNoRows) {
		return DeveloperAgentCLIProfile{}, ErrNotFound
	} else if err != nil {
		return DeveloperAgentCLIProfile{}, err
	}
	return value, nil
}

func (r *PostgresRepository) ListDeveloperAgentCLIProfiles(ctx context.Context) ([]DeveloperAgentCLIProfile, error) {
	rows, err := r.query.Query(ctx, "SELECT cli_id,enabled,COALESCE(gateway_id,''),model,revision,updated_by,updated_at FROM platform_developer_agent_cli_profiles ORDER BY cli_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []DeveloperAgentCLIProfile{}
	for rows.Next() {
		value, scanErr := scanDeveloperAgentCLIProfile(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) SaveDeveloperAgentCLIProfile(ctx context.Context, value DeveloperAgentCLIProfile, expected uint64) (DeveloperAgentCLIProfile, error) {
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, "INSERT INTO platform_developer_agent_cli_profiles(cli_id,enabled,gateway_id,model,revision,updated_by,updated_at) VALUES($1,$2,NULLIF($3,''),$4,1,$5,$6) ON CONFLICT(cli_id) DO NOTHING RETURNING cli_id,enabled,COALESCE(gateway_id,''),model,revision,updated_by,updated_at", value.CLIID, value.Enabled, value.GatewayID, value.Model, value.UpdatedBy, value.UpdatedAt)
	} else {
		row = r.query.QueryRow(ctx, "UPDATE platform_developer_agent_cli_profiles SET enabled=$2,gateway_id=NULLIF($3,''),model=$4,revision=revision+1,updated_by=$5,updated_at=$6 WHERE cli_id=$1 AND revision=$7 RETURNING cli_id,enabled,COALESCE(gateway_id,''),model,revision,updated_by,updated_at", value.CLIID, value.Enabled, value.GatewayID, value.Model, value.UpdatedBy, value.UpdatedAt, expected)
	}
	saved, err := scanDeveloperAgentCLIProfile(row)
	if errors.Is(err, ErrNotFound) {
		return DeveloperAgentCLIProfile{}, ErrRevisionConflict
	}
	return saved, err
}

func advancePlatformCredential(ctx context.Context, tx pgx.Tx, value encryptedPlatformCredential, expected uint64) error {
	if expected == 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, "UPDATE platform_llm_credentials SET configured=true,revision=$2,updated_at=$3 WHERE gateway_id=$1 AND revision=$4", value.GatewayID, value.Revision, value.UpdatedAt, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRevisionConflict
	}
	return nil
}
