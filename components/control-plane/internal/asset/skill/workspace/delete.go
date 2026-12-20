package skillworkspace

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

type deletingRepository interface {
	DeleteWith(context.Context, string, uint64, func(Draft) error) error
}

// DeleteWith 保持工作区行锁直到运行目录删除完成；回调失败时保留草稿供重试。
func (r *PostgresRepository) DeleteWith(ctx context.Context, id string, expected uint64, remove func(Draft) error) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var raw []byte
	var revision uint64
	err = tx.QueryRow(ctx, "SELECT draft,revision FROM skill_workspace_drafts WHERE id=$1 FOR UPDATE", id).Scan(&raw, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if revision != expected {
		return ErrRevisionConflict
	}
	var value Draft
	if err = json.Unmarshal(raw, &value); err != nil {
		return err
	}
	value.Revision = revision
	if err = remove(value); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM skill_workspace_drafts WHERE id=$1 AND revision=$2", id, expected); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
