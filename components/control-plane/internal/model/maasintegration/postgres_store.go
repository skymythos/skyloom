package maasintegration

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore 独立于工作区成员关系保存平台选择和交付回执。
type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

// Migrate 保留已有回执，重复启动不重置选择或密钥代次。
func (s *PostgresStore) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS maas_integration_selection (
		id boolean PRIMARY KEY DEFAULT true CHECK(id), selected boolean NOT NULL DEFAULT false,
		ready boolean NOT NULL DEFAULT false, revision bigint NOT NULL DEFAULT 0,
		binding text NOT NULL DEFAULT '', credential_revision bigint NOT NULL DEFAULT 0,
		last_error text NOT NULL DEFAULT '');
		INSERT INTO maas_integration_selection(id) VALUES(true) ON CONFLICT DO NOTHING;
		CREATE TABLE IF NOT EXISTS maas_integration_accounts (
		user_id text PRIMARY KEY, state text NOT NULL, credential_revision bigint NOT NULL DEFAULT 0,
		remote_key_id text NOT NULL DEFAULT '', generation bigint NOT NULL DEFAULT 0,
		last_error text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
		ALTER TABLE maas_integration_accounts ALTER COLUMN generation TYPE bigint;`)
	return err
}

func (s *PostgresStore) LoadSelection(ctx context.Context) (selection, error) {
	var value selection
	err := s.pool.QueryRow(ctx, `SELECT selected,ready,revision,binding,credential_revision,last_error FROM maas_integration_selection WHERE id`).Scan(&value.Selected, &value.Ready, &value.Revision, &value.Binding, &value.CredentialRevision, &value.Error)
	return value, err
}

func (s *PostgresStore) Select(ctx context.Context, binding string, expected uint64) (selection, error) {
	var value selection
	err := s.pool.QueryRow(ctx, `UPDATE maas_integration_selection SET selected=true,ready=false,revision=revision+1,binding=$1,last_error='' WHERE id AND revision=$2 AND NOT selected RETURNING selected,ready,revision,binding,credential_revision,last_error`, binding, expected).Scan(&value.Selected, &value.Ready, &value.Revision, &value.Binding, &value.CredentialRevision, &value.Error)
	if errors.Is(err, pgx.ErrNoRows) {
		return selection{}, ErrConflict
	}
	return value, err
}

func (s *PostgresStore) SavePlatform(ctx context.Context, ready bool, revision uint64, problem string) error {
	_, err := s.pool.Exec(ctx, `UPDATE maas_integration_selection SET ready=$1,credential_revision=$2,last_error=$3 WHERE id`, ready, revision, problem)
	return err
}

func (s *PostgresStore) LoadAccount(ctx context.Context, userID string) (account, error) {
	value := account{UserID: userID, State: "pending"}
	err := s.pool.QueryRow(ctx, `SELECT state,credential_revision,remote_key_id,generation,last_error,updated_at FROM maas_integration_accounts WHERE user_id=$1`, userID).Scan(&value.State, &value.CredentialRevision, &value.RemoteKeyID, &value.Generation, &value.Error, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return value, nil
	}
	return value, err
}

func (s *PostgresStore) SaveAccount(ctx context.Context, value account) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO maas_integration_accounts(user_id,state,credential_revision,remote_key_id,generation,last_error,updated_at) VALUES($1,$2,$3,$4,$5,$6,now()) ON CONFLICT(user_id) DO UPDATE SET state=excluded.state,credential_revision=excluded.credential_revision,remote_key_id=excluded.remote_key_id,generation=excluded.generation,last_error=excluded.last_error,updated_at=excluded.updated_at`, value.UserID, value.State, value.CredentialRevision, value.RemoteKeyID, value.Generation, value.Error)
	return err
}

// WithLock 跨副本串行处理一个账号；占用时返回 errBusy，不等待另一个 HTTP 请求。
// 独立连接持有事务锁，避免锁等待者耗尽业务连接池；远端失败不回滚已提交的交付回执。
func (s *PostgresStore) WithLock(ctx context.Context, key string, action func(context.Context) error) error {
	connection, err := pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	defer func() { _ = connection.Close(ctx) }()
	tx, err := connection.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var acquired bool
	if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))`, "maas-integration:"+key).Scan(&acquired); err != nil {
		return err
	}
	if !acquired {
		return errBusy
	}
	if err = action(ctx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
