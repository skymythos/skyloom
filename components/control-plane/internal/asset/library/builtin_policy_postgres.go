package assetlibrary

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresBuiltinMCPPolicyStore 将策略和审计写入同一事务，读取不缓存以支持实时撤销。
type PostgresBuiltinMCPPolicyStore struct{ pool *pgxpool.Pool }

// NewPostgresBuiltinMCPPolicyStore 使用 Marketplace repository 的 Migrate 建表。
func NewPostgresBuiltinMCPPolicyStore(pool *pgxpool.Pool) *PostgresBuiltinMCPPolicyStore {
	return &PostgresBuiltinMCPPolicyStore{pool: pool}
}

func (s *PostgresBuiltinMCPPolicyStore) GetBuiltinMCPPolicy(ctx context.Context, id string) (BuiltinMCPPolicy, error) {
	var policy BuiltinMCPPolicy
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT asset_id::text,enabled,allowed_tools,revision,updated_by,updated_at FROM marketplace_builtin_mcp_policies WHERE asset_id=$1`, id).Scan(&policy.AssetID, &policy.Enabled, &raw, &policy.Revision, &policy.UpdatedBy, &policy.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return policy, ErrNotFound
	}
	if err != nil {
		return policy, err
	}
	policy.Builtin = true
	err = json.Unmarshal(raw, &policy.AllowedTools)
	return policy, err
}

// SaveBuiltinMCPPolicy 的 CAS 与审计原子提交；并发首次创建只允许一笔 revision=1。
func (s *PostgresBuiltinMCPPolicyStore) SaveBuiltinMCPPolicy(ctx context.Context, policy BuiltinMCPPolicy, expected uint64) (BuiltinMCPPolicy, error) {
	if policy.Revision != expected+1 {
		return BuiltinMCPPolicy{}, ErrRevisionConflict
	}
	raw, err := json.Marshal(policy.AllowedTools)
	if err != nil {
		return BuiltinMCPPolicy{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return BuiltinMCPPolicy{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	query := `UPDATE marketplace_builtin_mcp_policies SET enabled=$2,allowed_tools=$3,revision=$4,updated_by=$5,updated_at=$6 WHERE asset_id=$1 AND revision=$7`
	if expected == 0 {
		query = `INSERT INTO marketplace_builtin_mcp_policies(asset_id,enabled,allowed_tools,revision,updated_by,updated_at) SELECT $1,$2,$3,$4,$5,$6 WHERE $7::bigint=0 ON CONFLICT(asset_id) DO NOTHING`
	}
	command, err := tx.Exec(ctx, query, policy.AssetID, policy.Enabled, raw, policy.Revision, policy.UpdatedBy, policy.UpdatedAt, expected)
	if err != nil {
		return BuiltinMCPPolicy{}, err
	}
	if command.RowsAffected() != 1 {
		return BuiltinMCPPolicy{}, ErrRevisionConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO marketplace_builtin_mcp_policy_audit(asset_id,revision,enabled,allowed_tools,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6)`, policy.AssetID, policy.Revision, policy.Enabled, raw, policy.UpdatedBy, policy.UpdatedAt)
	if err != nil {
		return BuiltinMCPPolicy{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return BuiltinMCPPolicy{}, err
	}
	return policy, nil
}
