package workspaceagent

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) EditQueuedMessage(ctx context.Context, userID, workspaceID, conversationID, turnID, text string, expectedRevision uint64, now time.Time) (Turn, error) {
	if r == nil || r.pool == nil || strings.TrimSpace(text) == "" || expectedRevision == 0 {
		return Turn{}, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Turn{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, conversationID); err != nil {
		return Turn{}, err
	}
	var messageID string
	err = tx.QueryRow(ctx, `SELECT turn.message_id FROM workspace_agent_turns turn JOIN workspace_agent_turn_jobs job ON job.turn_id=turn.id WHERE turn.id=$1 AND turn.user_id=$2 AND turn.workspace_id=$3 AND turn.conversation_id=$4 AND turn.status='queued' AND turn.revision=$5 AND job.state='queued' AND job.attempts=0 FOR UPDATE OF turn,job`, turnID, userID, workspaceID, conversationID, expectedRevision).Scan(&messageID)
	if err != nil {
		if err == pgx.ErrNoRows {
			var owned bool
			if queryErr := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_turns WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND conversation_id=$4)`, turnID, userID, workspaceID, conversationID).Scan(&owned); queryErr != nil {
				return Turn{}, queryErr
			}
			if owned {
				return Turn{}, ErrConflict
			}
			return Turn{}, ErrNotFound
		}
		return Turn{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workspace_chat_messages SET text=$2 WHERE id=$1`, messageID, text); err != nil {
		return Turn{}, err
	}
	turn, err := scanTurn(tx.QueryRow(ctx, `UPDATE workspace_agent_turns SET revision=revision+1,updated_at=$2 WHERE id=$1 RETURNING `+turnColumns, turnID, now))
	if err != nil {
		return Turn{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Turn{}, err
	}
	return turn, nil
}
