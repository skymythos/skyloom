package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) ClaimRunnerDispatchAuthority(ctx context.Context, scope native.ProjectDispatchAuthority) (*native.ProjectDispatchAuthority, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	o := runnerAuthorityOperation(scope)
	if err = lockDispatchProject(ctx, tx, o); err != nil {
		return nil, err
	}
	value, owner, err := readRunnerAuthority(ctx, tx, scope)
	if err == nil {
		if owner != "runner" {
			return nil, nil
		}
		return value, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	value, err = createRunnerDispatchAuthority(ctx, tx, scope)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return value, nil
}

func createRunnerDispatchAuthority(ctx context.Context, tx pgx.Tx, scope native.ProjectDispatchAuthority) (*native.ProjectDispatchAuthority, error) {
	var legacy bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_project_dispatches WHERE document->'operation'->>'organizationId'=$1 AND document->'operation'->>'userId'=$2 AND document->'operation'->>'workspaceId'=$3 AND document->'operation'->>'projectId'=$4 AND document->'operation'->>'parentConversationId'=$5)`, scope.OrganizationID, scope.UserID, scope.WorkspaceID, scope.ProjectID, scope.ParentConversationID).Scan(&legacy)
	if err != nil {
		return nil, err
	}
	owner := "runner"
	if legacy {
		owner = "legacy_pg"
	}
	scope.Epoch = 1
	_, err = tx.Exec(ctx, `INSERT INTO workspace_agent_project_dispatch_authorities(scope_key,owner,document) VALUES($1,$2,$3)`, runnerAuthorityKey(scope), owner, runnerAuthorityJSON(scope))
	if err != nil {
		return nil, err
	}
	if legacy {
		return nil, nil
	}
	return new(scope), nil
}

func readRunnerAuthority(ctx context.Context, q dispatchQuery, scope native.ProjectDispatchAuthority) (*native.ProjectDispatchAuthority, string, error) {
	var owner string
	var data []byte
	err := q.QueryRow(ctx, `SELECT owner,document FROM workspace_agent_project_dispatch_authorities WHERE scope_key=$1`, runnerAuthorityKey(scope)).Scan(&owner, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	var value native.ProjectDispatchAuthority
	if json.Unmarshal(data, &value) != nil {
		return nil, "", ErrInvalid
	}
	return &value, owner, nil
}

func (r *PostgresRepository) RunnerDispatchAuthority(ctx context.Context, scope native.ProjectDispatchAuthority) (*native.ProjectDispatchAuthority, error) {
	value, owner, err := readRunnerAuthority(ctx, r.pool, scope)
	if errors.Is(err, ErrNotFound) || err == nil && owner != "runner" {
		return nil, nil
	}
	return value, err
}

func (r *PostgresRepository) RunnerDispatchAuthorities(ctx context.Context) ([]native.ProjectDispatchAuthority, error) {
	rows, err := r.pool.Query(ctx, `WITH chosen AS (SELECT scope_key FROM workspace_agent_project_dispatch_authorities WHERE owner='runner' ORDER BY last_polled_at,scope_key LIMIT 16 FOR UPDATE SKIP LOCKED) UPDATE workspace_agent_project_dispatch_authorities a SET last_polled_at=clock_timestamp() FROM chosen WHERE a.scope_key=chosen.scope_key RETURNING a.document`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []native.ProjectDispatchAuthority{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value native.ProjectDispatchAuthority
		if json.Unmarshal(raw, &value) != nil {
			return nil, ErrInvalid
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func guardLegacyDispatchAuthority(ctx context.Context, tx pgx.Tx, o ProjectThreadDispatchOperation) error {
	scope := native.ProjectDispatchAuthority{OrganizationID: o.OrganizationID, UserID: o.UserID, WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ParentConversationID: o.ParentConversationID}
	_, owner, err := readRunnerAuthority(ctx, tx, scope)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if owner == "runner" {
		return ErrConflict
	}
	return nil
}
