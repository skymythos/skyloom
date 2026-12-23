package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) RunnerDispatchRegistration(ctx context.Context, scope native.ProjectDispatchAuthority, id string) (api.ProjectDispatchRecord, error) {
	var raw []byte
	err := r.pool.QueryRow(ctx, `SELECT document FROM workspace_agent_runner_dispatch_registrations WHERE scope_key=$1 AND operation_id=$2`, runnerAuthorityKey(scope), id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.ProjectDispatchRecord{}, ErrNotFound
	}
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	var value api.ProjectDispatchRecord
	if json.Unmarshal(raw, &value) != nil {
		return value, ErrInvalid
	}
	return value, nil
}

func (r *PostgresRepository) SaveRunnerDispatchRegistration(ctx context.Context, value api.ProjectDispatchRecord) (api.ProjectDispatchRecord, error) {
	_, err := r.pool.Exec(ctx, `INSERT INTO workspace_agent_runner_dispatch_registrations(scope_key,operation_id,document) VALUES($1,$2,$3) ON CONFLICT(scope_key,operation_id) DO NOTHING`, runnerAuthorityKey(value.Authority), value.Operation.ID, dispatchPayload(value))
	if err != nil {
		return value, err
	}
	stored, err := r.RunnerDispatchRegistration(ctx, value.Authority, value.Operation.ID)
	if err != nil {
		return value, err
	}
	if stored.InputSHA256 != value.InputSHA256 {
		return stored, ErrIdempotencyConflict
	}
	return stored, nil
}
