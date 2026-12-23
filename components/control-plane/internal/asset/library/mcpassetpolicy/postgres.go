package mcpassetpolicy

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore 将全量 MCP 资产策略和审计写入同一事务，读取不缓存以支持实时生效。
type PostgresStore struct{ pool *pgxpool.Pool }

// NewPostgresStore 使用 Marketplace repository 的 Migrate 建表。
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

func (s *PostgresStore) GetMCPAssetPolicy(ctx context.Context, id string) (Policy, error) {
	var policy Policy
	var defaultPolicy string
	var raw []byte
	err := s.pool.QueryRow(
		ctx,
		`SELECT asset_id::text,enabled,default_policy,tool_policies,revision,updated_by,updated_at FROM marketplace_mcp_asset_policies WHERE asset_id=$1`,
		id,
	).Scan(&policy.AssetID, &policy.Enabled, &defaultPolicy, &raw, &policy.Revision, &policy.UpdatedBy, &policy.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return policy, ErrNotFound
	}
	if err != nil {
		return policy, err
	}
	policy.DefaultPolicy = ToolExecutionPolicy(defaultPolicy)
	if err = json.Unmarshal(raw, &policy.ToolPolicies); err != nil {
		return policy, err
	}
	if policy.ToolPolicies == nil {
		policy.ToolPolicies = map[string]ToolExecutionPolicy{}
	}
	return policy, nil
}

// SaveMCPAssetPolicy 的 CAS 与审计原子提交；并发首次创建只允许一笔 revision=1。
func (s *PostgresStore) SaveMCPAssetPolicy(ctx context.Context, policy Policy, expected uint64) (Policy, error) {
	if policy.Revision != expected+1 {
		return Policy{}, ErrRevisionConflict
	}
	normalized := CloneToolPolicies(policy.ToolPolicies)
	raw, err := json.Marshal(normalized)
	if err != nil {
		return Policy{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Policy{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	query := `UPDATE marketplace_mcp_asset_policies SET enabled=$2,default_policy=$3,tool_policies=$4,revision=$5,updated_by=$6,updated_at=$7 WHERE asset_id=$1 AND revision=$8`
	if expected == 0 {
		query = `INSERT INTO marketplace_mcp_asset_policies(asset_id,enabled,default_policy,tool_policies,revision,updated_by,updated_at) SELECT $1,$2,$3,$4,$5,$6,$7 WHERE $8::bigint=0 ON CONFLICT(asset_id) DO NOTHING`
	}
	command, err := tx.Exec(ctx, query, policy.AssetID, policy.Enabled, string(policy.DefaultPolicy), raw, policy.Revision, policy.UpdatedBy, policy.UpdatedAt, expected)
	if err != nil {
		return Policy{}, err
	}
	if command.RowsAffected() != 1 {
		return Policy{}, ErrRevisionConflict
	}
	_, err = tx.Exec(
		ctx,
		`INSERT INTO marketplace_mcp_asset_policy_audit(asset_id,revision,enabled,default_policy,tool_policies,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		policy.AssetID, policy.Revision, policy.Enabled, string(policy.DefaultPolicy), raw, policy.UpdatedBy, policy.UpdatedAt,
	)
	if err != nil {
		return Policy{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Policy{}, err
	}
	out := policy
	out.ToolPolicies = normalized
	return out, nil
}
