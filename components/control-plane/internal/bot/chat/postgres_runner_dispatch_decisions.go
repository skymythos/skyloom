package workspaceagent

import (
	"context"
	"errors"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) RecordRunnerDispatchDecision(ctx context.Context, scope native.ProjectDispatchAuthority, q api.ProjectDispatchDecision) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockDispatchProject(ctx, tx, runnerAuthorityOperation(scope)); err != nil {
		return err
	}
	value, owner, err := readRunnerAuthority(ctx, tx, scope)
	if err != nil {
		return err
	}
	if owner != "runner" || *value != scope {
		return ErrForbidden
	}
	replay, err := runnerDispatchDecisionReplay(ctx, tx, scope, q)
	if err != nil || replay {
		return err
	}
	if err = insertRunnerDispatchDecision(ctx, tx, scope, q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func insertRunnerDispatchDecision(ctx context.Context, tx pgx.Tx, scope native.ProjectDispatchAuthority, q api.ProjectDispatchDecision) error {
	id := projectdispatch.ID(scope, api.ProjectDispatchRequest{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: q.OperationRevision})
	var cancelled bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_runner_dispatch_decisions WHERE scope_key=$1 AND operation_id=$2 AND applied AND decision IN ('cancel','reject'))`, runnerAuthorityKey(scope), id).Scan(&cancelled)
	if err != nil {
		return err
	}
	if cancelled && q.Decision == "approve" {
		return ErrConflict
	}
	key, digest := runnerDecisionKey(q)
	_, err = tx.Exec(ctx, `INSERT INTO workspace_agent_runner_dispatch_decisions(scope_key,operation_id,operation_revision,request_sha256,command_key,command_sha256,decision,document) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, runnerAuthorityKey(scope), id, q.OperationRevision, q.RequestSHA256, key, digest, q.Decision, dispatchPayload(q))
	return err
}

func (r *PostgresRepository) RunnerDispatchDecisionReplay(ctx context.Context, scope native.ProjectDispatchAuthority, q api.ProjectDispatchDecision) (bool, error) {
	return runnerDispatchDecisionReplay(ctx, r.pool, scope, q)
}

func runnerDispatchDecisionReplay(ctx context.Context, query dispatchQuery, scope native.ProjectDispatchAuthority, q api.ProjectDispatchDecision) (bool, error) {
	key, digest := runnerDecisionKey(q)
	var previous string
	err := query.QueryRow(ctx, `SELECT command_sha256 FROM workspace_agent_runner_dispatch_decisions WHERE scope_key=$1 AND command_key=$2`, runnerAuthorityKey(scope), key).Scan(&previous)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if previous != digest {
		return false, ErrIdempotencyConflict
	}
	return true, nil
}

func (r *PostgresRepository) RunnerDispatchApproved(ctx context.Context, scope native.ProjectDispatchAuthority, o api.ProjectDispatchOperation) (bool, error) {
	var decision, digest string
	var revision uint64
	err := r.pool.QueryRow(ctx, `SELECT decision,request_sha256,operation_revision FROM workspace_agent_runner_dispatch_decisions WHERE scope_key=$1 AND operation_id=$2 AND applied ORDER BY id DESC LIMIT 1`, runnerAuthorityKey(scope), o.ID).Scan(&decision, &digest, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && decision == "approve" && digest == o.RequestSHA256 && revision == o.OperationRevision, err
}
