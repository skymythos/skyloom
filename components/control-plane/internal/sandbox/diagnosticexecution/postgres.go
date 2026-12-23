package diagnosticexecution

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// PostgresRepository 将摘要、范围、引用与恢复租约保存在 PostgreSQL，不保存执行正文。
type PostgresRepository struct{ pool *pgxpool.Pool }

// NewPostgresRepository 需要显式传入连接池，Migrate 由启动装配决定是否执行。
func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}

// Migrate 只添加诊断元数据表，在多副本启动时串行执行 DDL。
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('fusion:diagnosticexecution:migrations'))`); err != nil {
		return err
	}
	for _, name := range []string{"001_diagnostic_receipts.sql", "002_origin_lookup.sql"} {
		body, readErr := migrations.ReadFile("migrations/" + name)
		if readErr != nil {
			return readErr
		}
		if _, err = tx.Exec(ctx, string(body)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

const columns = `id,scope,execution_id,phase,digest,body_ref,state,ready,created_at,expires_at,learning_state,lease_token,lease_until`

type scanner interface{ Scan(...any) error }

func scanReceipt(row scanner) (Receipt, error) {
	var receipt Receipt
	var raw []byte
	var leaseUntil *time.Time
	err := row.Scan(&receipt.ID, &raw, &receipt.ExecutionID, &receipt.Phase, &receipt.Digest, &receipt.BodyRef, &receipt.State, &receipt.Ready, &receipt.CreatedAt, &receipt.ExpiresAt, &receipt.LearningState, &receipt.LeaseToken, &leaseUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, ErrNotFound
	}
	if err != nil {
		return Receipt{}, err
	}
	if json.Unmarshal(raw, &receipt.Scope) != nil {
		return Receipt{}, ErrInvalid
	}
	if leaseUntil != nil {
		receipt.LeaseUntil = *leaseUntil
	}
	receipt.Outcome = executionOutcome(receipt)
	return receipt, nil
}

func scopeDigest(scope Scope) string {
	raw, _ := json.Marshal(scope)
	return digestBytes(raw)
}

// Insert 的 ON CONFLICT 不覆盖原元数据，数据库唯一约束是并发幂等权威。
func (r *PostgresRepository) Insert(ctx context.Context, value Receipt) (Receipt, error) {
	raw, err := json.Marshal(value.Scope)
	if err != nil {
		return Receipt{}, err
	}
	_, err = r.pool.Exec(ctx, `INSERT INTO sandbox_diagnostic_receipts
 (id,scope,scope_digest,user_id,workspace_id,conversation_id,turn_id,delegation_id,context_id,execution_id,phase,digest,body_ref,state,created_at,expires_at,learning_state)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) ON CONFLICT DO NOTHING`,
		value.ID, raw, scopeDigest(value.Scope), value.Scope.UserID, value.Scope.Target.WorkspaceID,
		value.Scope.Origin.ConversationID, value.Scope.Origin.TurnID, value.Scope.DelegationID, value.Scope.ContextID,
		value.ExecutionID, value.Phase, value.Digest, value.BodyRef, value.State, value.CreatedAt, value.ExpiresAt, value.LearningState)
	if err != nil {
		return Receipt{}, err
	}
	stored, err := r.Get(ctx, value.ID)
	if err != nil {
		return Receipt{}, err
	}
	if stored.Scope != value.Scope || stored.ExecutionID != value.ExecutionID || stored.Phase != value.Phase || stored.Digest != value.Digest {
		return Receipt{}, ErrConflict
	}
	if stored.State == "revoked" {
		return Receipt{}, ErrDenied
	}
	return stored, nil
}

// Get 返回包含内部对象引用的元数据，调用方必须经过 Service 授权后读取正文。
func (r *PostgresRepository) Get(ctx context.Context, id string) (Receipt, error) {
	return scanReceipt(r.pool.QueryRow(ctx, "SELECT "+columns+" FROM sandbox_diagnostic_receipts WHERE id=$1", id))
}

// List 的范围包含 actor、workspace、两代次、delegation、context 与来源。
func (r *PostgresRepository) List(ctx context.Context, scope Scope, executionID string, limit int) ([]Receipt, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+columns+` FROM sandbox_diagnostic_receipts
 WHERE scope_digest=$1 AND ($2='' OR execution_id=$2) ORDER BY created_at,id LIMIT $3`, scopeDigest(scope), executionID, limit)
	if err != nil {
		return nil, err
	}
	return collectReceipts(rows)
}

func collectReceipts(rows pgx.Rows) ([]Receipt, error) {
	defer rows.Close()
	values := make([]Receipt, 0)
	for rows.Next() {
		value, err := scanReceipt(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
