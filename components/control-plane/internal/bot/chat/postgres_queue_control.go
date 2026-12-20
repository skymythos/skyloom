package workspaceagent

import (
	"context"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
	"time"
)

func (r *PostgresRepository) queueState(ctx context.Context, conversation string) (api.QueueState, error) {
	state := api.QueueState{Revision: 1}
	err := r.pool.QueryRow(ctx, `SELECT revision,paused,editing_turn_id FROM workspace_chat_queue_controls WHERE conversation_id=$1`, conversation).Scan(&state.Revision, &state.Paused, &state.EditingTurnID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return state, err
}

func (r *PostgresRepository) ControlQueue(ctx context.Context, user, ws, conversation string, command api.QueueControl, now time.Time) (api.QueueState, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return api.QueueState{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, conversation); err != nil {
		return api.QueueState{}, err
	}
	if err = prepareQueueControl(ctx, tx, user, ws, conversation); err != nil {
		return api.QueueState{}, err
	}
	state := api.QueueState{}
	err = tx.QueryRow(ctx, `SELECT revision,paused,editing_turn_id FROM workspace_chat_queue_controls WHERE conversation_id=$1 FOR UPDATE`, conversation).Scan(&state.Revision, &state.Paused, &state.EditingTurnID)
	if err != nil {
		return state, err
	}
	next, err := queueStateTransition(state, command)
	if err != nil {
		return state, err
	}
	if err = lockQueueJobs(ctx, tx, conversation); err != nil {
		return state, err
	}
	if queueTargetAction(command.Action) {
		if err = applyQueueTarget(ctx, tx, conversation, command, next.Revision, now); err != nil {
			return state, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE workspace_chat_queue_controls SET revision=$2,paused=$3,editing_turn_id=$4 WHERE conversation_id=$1`, conversation, next.Revision, next.Paused, next.EditingTurnID)
	if err != nil {
		return state, err
	}
	return next, tx.Commit(ctx)
}

func lockQueueJobs(ctx context.Context, tx pgx.Tx, conversation string) error {
	rows, err := tx.Query(ctx, `SELECT job.run_id FROM workspace_agent_turn_jobs job JOIN workspace_agent_turns turn ON turn.id=job.turn_id WHERE turn.conversation_id=$1 AND job.state='queued' FOR UPDATE OF job`, conversation)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return err
		}
	}
	return rows.Err()
}

func applyQueueTarget(ctx context.Context, tx pgx.Tx, conversation string, command api.QueueControl, priority uint64, now time.Time) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT turn.id FROM workspace_agent_turns turn JOIN workspace_agent_turn_jobs job ON job.turn_id=turn.id WHERE turn.id=$1 AND turn.conversation_id=$2 AND turn.revision=$3 AND turn.status='queued' AND job.state='queued' AND job.attempts=0 FOR UPDATE OF turn,job`, command.TurnID, conversation, command.ExpectedRevision).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if command.Action == "insert" {
		if _, err = tx.Exec(ctx, `UPDATE workspace_agent_turns SET queue_priority=$2,updated_at=$3 WHERE id=$1`, id, priority, now); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE workspace_agent_turn_jobs SET queue_priority=$2 WHERE turn_id=$1`, id, priority)
	}
	return err
}

func prepareQueueControl(ctx context.Context, tx pgx.Tx, user, ws, conversation string) error {
	var owned bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL)`, conversation, user, ws).Scan(&owned)
	if err != nil {
		return err
	}
	if !owned {
		return ErrNotFound
	}
	_, err = tx.Exec(ctx, `INSERT INTO workspace_chat_queue_controls(conversation_id) VALUES($1) ON CONFLICT DO NOTHING`, conversation)
	return err
}

func queueTargetAction(action string) bool { return action == "begin_edit" || action == "insert" }

// Lock only the selected conversation. Acquiring locks in a sorted WHERE
// expression would lock other candidates before LIMIT and serialize all chats.
// A nonblocking lock also avoids inversion with controls that lock jobs next.
func claimQueueControl(ctx context.Context, tx pgx.Tx, conversation string) error {
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))`, conversation).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return ErrJobUnavailable
	}
	var ready bool
	err := tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM workspace_chat_queue_controls WHERE conversation_id=$1 AND (paused OR editing_turn_id<>''))`, conversation).Scan(&ready)
	if err != nil {
		return err
	}
	if !ready {
		return ErrJobUnavailable
	}
	return nil
}
