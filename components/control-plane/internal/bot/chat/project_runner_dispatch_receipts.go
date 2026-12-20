package workspaceagent

import (
	"context"
	"encoding/json"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (r *PostgresRepository) ApplyRunnerDispatchDecision(ctx context.Context, scope native.ProjectDispatchAuthority, q api.ProjectDispatchDecision) error {
	key, digest := runnerDecisionKey(q)
	result, err := r.pool.Exec(ctx, `UPDATE workspace_agent_runner_dispatch_decisions SET applied=true WHERE scope_key=$1 AND command_key=$2 AND command_sha256=$3`, runnerAuthorityKey(scope), key, digest)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func (r *PostgresRepository) PendingRunnerDispatchDecisions(ctx context.Context, scope native.ProjectDispatchAuthority, id string) ([]api.ProjectDispatchDecision, error) {
	rows, err := r.pool.Query(ctx, `SELECT document FROM workspace_agent_runner_dispatch_decisions WHERE scope_key=$1 AND operation_id=$2 AND NOT applied ORDER BY id`, runnerAuthorityKey(scope), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []api.ProjectDispatchDecision{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value api.ProjectDispatchDecision
		if json.Unmarshal(raw, &value) != nil {
			return nil, ErrInvalid
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func recoverRunnerDispatchDecisions(ctx context.Context, repo runnerDispatchRegistry, record api.ProjectDispatchRecord) error {
	values, err := repo.PendingRunnerDispatchDecisions(ctx, record.Authority, record.Operation.ID)
	if err != nil {
		return err
	}
	for _, value := range values {
		key, digest := runnerDecisionKey(value)
		if record.Commands[key] != digest {
			continue
		}
		if err = repo.ApplyRunnerDispatchDecision(ctx, record.Authority, value); err != nil {
			return err
		}
	}
	return nil
}
