package environmentconfig

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5"
)

type environmentVariablesBatch interface {
	ListEnvironmentVariablesIn(context.Context, []string) ([]SecretValue, error)
}

// detailVariables 对可管理的环境批量读取，环境数量不增加实际 Postgres 查询次数。
func (s *Service) detailVariables(ctx context.Context, p iam.Principal, environments []Environment) (map[string][]Variable, error) {
	ids := []string{}
	for _, env := range environments {
		if canManageEnvironmentRecord(p, env) {
			ids = append(ids, env.ID)
		}
	}
	out := map[string][]Variable{}
	if len(ids) == 0 {
		return out, nil
	}
	grouped, err := s.variableRowsForEnvironments(ctx, ids)
	if err != nil {
		return nil, err
	}

	for _, id := range ids {
		variables, err := s.projectVariables(ctx, grouped[id])
		if err != nil {
			return nil, err
		}
		out[id] = variables
	}
	return out, nil
}

// ListEnvironmentVariablesIn 一次读取 typed 变量和兼容旧平台值，不读取任何个人资产值。
func (r *PostgresRepository) ListEnvironmentVariablesIn(ctx context.Context, ids []string) ([]SecretValue, error) {
	rows, err := r.pool.Query(ctx, `SELECT environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at FROM environment_config_values WHERE environment_id=ANY($1) AND user_id='' AND artifact_id='' AND artifact_kind IN ('','environment-variable') ORDER BY environment_id,key`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SecretValue, error) { return scanValue(row) })
}

func (s *Service) variableRowsForEnvironments(ctx context.Context, ids []string) (map[string][]SecretValue, error) {
	grouped := map[string][]SecretValue{}
	if batch, ok := s.repository.(environmentVariablesBatch); ok {
		rows, err := batch.ListEnvironmentVariablesIn(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			grouped[row.EnvironmentID] = append(grouped[row.EnvironmentID], row)
		}
	} else {
		for _, id := range ids {
			rows, err := s.variableRows(ctx, id)
			if err != nil {
				return nil, err
			}
			grouped[id] = rows
		}
	}
	return grouped, nil
}
