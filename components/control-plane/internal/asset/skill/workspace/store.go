package skillworkspace

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type storingRepository interface {
	StoreWith(context.Context, Draft, uint64, func(Draft) error) (Draft, error)
}

// StoreWith 将草稿写入与运行目录 CAS 放在同一草稿事务中；回调失败不提交审计。
func (r *PostgresRepository) StoreWith(ctx context.Context, value Draft, expected uint64, sync func(Draft) error) (Draft, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Draft{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	repository := &PostgresRepository{query: tx}
	stored, err := repository.Store(ctx, value, expected)
	if err != nil {
		return Draft{}, err
	}
	if err := sync(stored); err != nil {
		return Draft{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Draft{}, err
	}
	return stored, nil
}
