package trackerconnector

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 迁移随二进制内嵌；bootstrap 装配只需调用 Migrate，不需要文件系统。
// 001 建立 tracker 定义与凭据；002 放开 jira provider 并新增 OAuth 表。
//
//go:embed migrations/001_tracker_connector.sql
var migration string

//go:embed migrations/002_jira_oauth.sql
var jiraOAuthMigration string

//go:embed migrations/003_oauth_redirect_uri.sql
var oauthRedirectMigration string

// pgQuerier 收敛 pgxpool 与 pgx.Tx 的公共查询能力，便于仓库方法在事务内复用。
type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// PostgresRepository 是 tracker connector 的 Postgres 持久化实现；部署级
// 定义与每用户凭据分表，凭据按 revision 保留历史以支持 CAS 与冻结选择。
type PostgresRepository struct {
	pool  *pgxpool.Pool
	query pgQuerier
}

// NewPostgresRepository 基于已有连接池创建仓库；连接生命周期由调用方管理。
func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool, query: pool}
}

// Migrate 执行内嵌迁移（幂等）；要求 users 表已由 identity 迁移创建
// （tracker_credentials/tracker_oauth_* 的 user_id 外键引用 users.id）。
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if _, err := r.query.Exec(ctx, migration); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, jiraOAuthMigration); err != nil {
		return err
	}
	_, err := r.query.Exec(ctx, oauthRedirectMigration)
	return err
}

// rowScanner 覆盖 pgx.Row 与 pgx.Rows 的 Scan 能力。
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
	rows, err := r.query.Query(ctx, "SELECT "+connectorColumns+" FROM tracker_connectors ORDER BY id")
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
	return scanConnector(r.query.QueryRow(ctx, "SELECT "+connectorColumns+" FROM tracker_connectors WHERE id=$1", id))
}

// SaveConnector 以 expected revision 做 CAS：0 表示仅新建，>0 表示更新；
// 冲突（含 base_url 唯一索引冲突）统一返回 ErrRevisionConflict。
func (r *PostgresRepository) SaveConnector(ctx context.Context, value Connector, expected uint64) (Connector, error) {
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, "INSERT INTO tracker_connectors(id,name,provider,base_url,api_base_url,enabled,revision) VALUES($1,$2,$3,$4,$5,$6,1) ON CONFLICT DO NOTHING RETURNING "+connectorColumns, value.ID, value.Name, value.Provider, value.BaseURL, value.APIBaseURL, value.Enabled)
	} else {
		row = r.query.QueryRow(ctx, "UPDATE tracker_connectors SET name=$2,provider=$3,base_url=$4,api_base_url=$5,enabled=$6,revision=revision+1,updated_at=now() WHERE id=$1 AND revision=$7 RETURNING "+connectorColumns, value.ID, value.Name, value.Provider, value.BaseURL, value.APIBaseURL, value.Enabled, expected)
	}
	saved, err := scanConnector(row)
	if errors.Is(err, ErrNotFound) {
		return Connector{}, ErrRevisionConflict
	}
	return saved, err
}

// joinedColumns 是凭据表与 revision 历史表联合查询的列清单，顺序与 scanCredential 一致。
const joinedColumns = "r.user_id,r.connector_id,COALESCE(r.ciphertext,''),COALESCE(r.wrapped_dek,''),COALESCE(r.key_version,''),r.configured,r.revision,r.updated_at"

func scanCredential(row rowScanner) (encryptedCredential, error) {
	var value encryptedCredential
	err := row.Scan(&value.UserID, &value.ConnectorID, &value.Ciphertext, &value.WrappedDEK, &value.KeyVersion, &value.Configured, &value.Revision, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return encryptedCredential{}, ErrNotFound
	}
	return value, err
}

func (r *PostgresRepository) ListCredentials(ctx context.Context, userID string) ([]encryptedCredential, error) {
	rows, err := r.query.Query(ctx, "SELECT "+joinedColumns+" FROM tracker_credentials c JOIN tracker_credential_revisions r ON r.user_id=c.user_id AND r.connector_id=c.connector_id AND r.revision=c.revision WHERE c.user_id=$1 ORDER BY c.connector_id", userID)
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

// GetCredential 返回当前凭据（revision=0）或指定历史 revision；当指定
// revision 之后已出现撤销墓碑时返回 ErrNotFound，避免删除后旧密文复用。
func (r *PostgresRepository) GetCredential(ctx context.Context, userID, connectorID string, revision uint64) (encryptedCredential, error) {
	if revision == 0 {
		return scanCredential(r.query.QueryRow(ctx, "SELECT "+joinedColumns+" FROM tracker_credentials c JOIN tracker_credential_revisions r ON r.user_id=c.user_id AND r.connector_id=c.connector_id AND r.revision=c.revision WHERE c.user_id=$1 AND c.connector_id=$2 AND c.configured=true", userID, connectorID))
	}
	return scanCredential(r.query.QueryRow(ctx, "SELECT "+joinedColumns+" FROM tracker_credentials c JOIN tracker_credential_revisions r ON r.user_id=c.user_id AND r.connector_id=c.connector_id WHERE c.user_id=$1 AND c.connector_id=$2 AND r.revision=$3 AND c.configured=true AND NOT EXISTS (SELECT 1 FROM tracker_credential_revisions revoked WHERE revoked.user_id=$1 AND revoked.connector_id=$2 AND revoked.revision>$3 AND NOT revoked.configured)", userID, connectorID, revision))
}

// SaveCredential 在同一事务内锁定当前凭据行、追加 revision 历史并更新指针；
// expected 与锁定值不一致时返回 ErrRevisionConflict，不写入任何历史。
func (r *PostgresRepository) SaveCredential(ctx context.Context, value encryptedCredential, expected uint64) (encryptedCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return encryptedCredential{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = r.reserveCredentialRow(ctx, tx, value, expected); err != nil {
		return encryptedCredential{}, err
	}
	value.Revision = expected + 1
	if _, err = tx.Exec(ctx, "INSERT INTO tracker_credential_revisions(user_id,connector_id,revision,ciphertext,wrapped_dek,key_version,configured,updated_at) VALUES($1,$2,$3,$4,$5,$6,true,$7)", value.UserID, value.ConnectorID, value.Revision, value.Ciphertext, value.WrappedDEK, value.KeyVersion, value.UpdatedAt); err != nil {
		return encryptedCredential{}, err
	}
	if err = r.advanceCredential(ctx, tx, value, expected); err != nil {
		return encryptedCredential{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return encryptedCredential{}, err
	}
	return value, nil
}

// reserveCredentialRow 锁定并校验 (user, connector) 的当前 revision；新建时
// 插入行，并发新建只有一个能成功，另一个得到 ErrRevisionConflict。
func (r *PostgresRepository) reserveCredentialRow(ctx context.Context, tx pgx.Tx, value encryptedCredential, expected uint64) error {
	var current uint64
	lockErr := tx.QueryRow(ctx, "SELECT revision FROM tracker_credentials WHERE user_id=$1 AND connector_id=$2 FOR UPDATE", value.UserID, value.ConnectorID).Scan(&current)
	switch {
	case expected == 0 && errors.Is(lockErr, pgx.ErrNoRows):
		tag, err := tx.Exec(ctx, "INSERT INTO tracker_credentials(user_id,connector_id,configured,revision,updated_at) VALUES($1,$2,true,1,$3) ON CONFLICT DO NOTHING", value.UserID, value.ConnectorID, value.UpdatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrRevisionConflict
		}
		return nil
	case lockErr != nil:
		return lockErr
	case current != expected:
		return ErrRevisionConflict
	default:
		return nil
	}
}

// advanceCredential 在历史写入成功后推进当前指针；expected>0 时用
// revision 条件再次 CAS，防止锁定后被其他事务插入。
func (r *PostgresRepository) advanceCredential(ctx context.Context, tx pgx.Tx, value encryptedCredential, expected uint64) error {
	if expected == 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, "UPDATE tracker_credentials SET configured=true,revision=$3,updated_at=$4 WHERE user_id=$1 AND connector_id=$2 AND revision=$5", value.UserID, value.ConnectorID, value.Revision, value.UpdatedAt, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRevisionConflict
	}
	return nil
}

// DeleteCredential 以 CAS 追加一条 Configured=false 的墓碑 revision；已删除的
// 凭据不再可被 GetCredential(revision=0) 读取。
func (r *PostgresRepository) DeleteCredential(ctx context.Context, userID, connectorID string, expected uint64, now time.Time) (encryptedCredential, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return encryptedCredential{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var current uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM tracker_credentials WHERE user_id=$1 AND connector_id=$2 FOR UPDATE", userID, connectorID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return encryptedCredential{}, ErrNotFound
	} else if err != nil {
		return encryptedCredential{}, err
	}
	if current != expected {
		return encryptedCredential{}, ErrRevisionConflict
	}
	revision := expected + 1
	if _, err = tx.Exec(ctx, "INSERT INTO tracker_credential_revisions(user_id,connector_id,revision,configured,updated_at) VALUES($1,$2,$3,false,$4)", userID, connectorID, revision, now); err != nil {
		return encryptedCredential{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE tracker_credentials SET configured=false,revision=$3,updated_at=$4 WHERE user_id=$1 AND connector_id=$2", userID, connectorID, revision, now); err != nil {
		return encryptedCredential{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return encryptedCredential{}, err
	}
	return encryptedCredential{UserID: userID, ConnectorID: connectorID, Configured: false, Revision: revision, UpdatedAt: now}, nil
}
