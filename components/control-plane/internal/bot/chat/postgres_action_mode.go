package workspaceagent

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) GetUserActionMode(ctx context.Context, userID string) (VersionedActionMode, error) {
	var value VersionedActionMode
	err := r.pool.QueryRow(ctx, `SELECT mode,revision FROM workspace_agent_user_action_modes WHERE user_id=$1`, userID).Scan(&value.Mode, &value.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return VersionedActionMode{Mode: ActionModeSmartApproval}, nil
	}
	return value, err
}

func (r *PostgresRepository) UpdateUserActionMode(ctx context.Context, userID string, mode ActionMode, expected uint64) (VersionedActionMode, error) {
	var value VersionedActionMode
	err := r.pool.QueryRow(ctx, `INSERT INTO workspace_agent_user_action_modes(user_id,mode,revision,updated_at) SELECT $1,$2,1,now() WHERE $3=0 ON CONFLICT (user_id) DO UPDATE SET mode=EXCLUDED.mode,revision=workspace_agent_user_action_modes.revision+1,updated_at=now() WHERE workspace_agent_user_action_modes.revision=$3 RETURNING mode,revision`, userID, mode, expected).Scan(&value.Mode, &value.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return VersionedActionMode{}, ErrConflict
	}
	return value, err
}

func (r *PostgresRepository) GetWorkspaceActionMode(ctx context.Context, workspaceID string) (VersionedActionMode, error) {
	var value VersionedActionMode
	err := r.pool.QueryRow(ctx, `SELECT maximum_mode,revision FROM workspace_agent_workspace_action_modes WHERE workspace_id=$1`, workspaceID).Scan(&value.Mode, &value.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return VersionedActionMode{Mode: ActionModeAutomatic}, nil
	}
	return value, err
}

func (r *PostgresRepository) UpdateWorkspaceActionMode(ctx context.Context, workspaceID string, mode ActionMode, expected uint64) (VersionedActionMode, error) {
	var value VersionedActionMode
	err := r.pool.QueryRow(ctx, `INSERT INTO workspace_agent_workspace_action_modes(workspace_id,maximum_mode,revision,updated_at) SELECT $1,$2,1,now() WHERE $3=0 ON CONFLICT (workspace_id) DO UPDATE SET maximum_mode=EXCLUDED.maximum_mode,revision=workspace_agent_workspace_action_modes.revision+1,updated_at=now() WHERE workspace_agent_workspace_action_modes.revision=$3 RETURNING maximum_mode,revision`, workspaceID, mode, expected).Scan(&value.Mode, &value.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return VersionedActionMode{}, ErrConflict
	}
	return value, err
}

func (r *PostgresRepository) UpdateConversationActionMode(ctx context.Context, userID, workspaceID, conversationID string, mode ActionMode, expected uint64) (Conversation, error) {
	row := r.pool.QueryRow(ctx, `UPDATE workspace_chat_conversations SET action_mode_requested=$4,action_mode_revision=action_mode_revision+1,updated_at=now() WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL AND action_mode_revision=$5 RETURNING `+conversationColumns, conversationID, userID, workspaceID, mode, expected)
	value, err := scanConversation(row)
	if errors.Is(err, ErrNotFound) {
		var exists bool
		if lookupErr := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL)`, conversationID, userID, workspaceID).Scan(&exists); lookupErr != nil {
			return Conversation{}, lookupErr
		}
		if exists {
			return Conversation{}, ErrConflict
		}
	}
	return value, err
}
