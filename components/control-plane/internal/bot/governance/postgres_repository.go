package botgovernance

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) AllowlistEntryExists(ctx context.Context, workspaceID, provider, externalChatID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM bot_chat_allowlist WHERE workspace_id=$1 AND provider=$2 AND external_chat_id=$3)`, workspaceID, provider, externalChatID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check chat allowlist: %w", err)
	}
	return exists, nil
}

func (r *PostgresRepository) GetPolicy(ctx context.Context, workspaceID string) (WorkspacePolicy, error) {
	policy := WorkspacePolicy{WorkspaceID: workspaceID}
	err := r.pool.QueryRow(ctx, `SELECT enforce_chat_allowlist FROM bot_workspace_policies WHERE workspace_id=$1`, workspaceID).Scan(&policy.EnforceChatAllowlist)
	if errors.Is(err, pgx.ErrNoRows) {
		// A Workspace without a row has never been governed: enforcement off.
		return policy, ErrNotFound
	}
	if err != nil {
		return WorkspacePolicy{}, fmt.Errorf("read chat allowlist policy: %w", err)
	}
	return policy, nil
}
