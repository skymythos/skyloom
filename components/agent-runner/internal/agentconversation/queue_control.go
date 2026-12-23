package agentconversation

import (
	"context"
	"database/sql"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type queueQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readQueueState(ctx context.Context, query queueQuery, conversation string) (api.QueueState, error) {
	state := api.QueueState{Revision: 1}
	err := query.QueryRowContext(ctx, `SELECT revision,paused,editing FROM queue_controls WHERE conversation=?`, conversation).Scan(&state.Revision, &state.Paused, &state.EditingTurnID)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return state, err
}

func (s *Store) ControlQueue(ctx context.Context, ws, conversation string, command api.QueueControl) (api.QueueState, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.QueueState{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.conversation(ctx, tx, ws, conversation); err != nil {
		return api.QueueState{}, err
	}
	state, err := readQueueState(ctx, tx, conversation)
	if err != nil {
		return state, err
	}
	next, err := api.NextQueueState(state, command)
	if err != nil {
		if err.Error() == "invalid" {
			return state, ErrInvalid
		}
		return state, ErrConflict
	}
	if command.Action == "begin_edit" || command.Action == "insert" {
		if err = s.validateQueueTarget(ctx, tx, ws, conversation, command, next.Revision); err != nil {
			return state, err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO queue_controls(conversation,revision,paused,editing) VALUES(?,?,?,?) ON CONFLICT(conversation) DO UPDATE SET revision=excluded.revision,paused=excluded.paused,editing=excluded.editing`, conversation, next.Revision, next.Paused, next.EditingTurnID)
	if err != nil {
		return state, err
	}
	return next, tx.Commit()
}

func (s *Store) validateQueueTarget(ctx context.Context, tx *sql.Tx, ws, conv string, command api.QueueControl, priority uint64) error {
	turn, err := s.turn(ctx, tx, ws, conv, command.TurnID)
	if err != nil {
		return err
	}
	if turn.Status != "queued" || turn.Revision != command.ExpectedRevision || turn.RetrySourceTurnID != "" {
		return ErrConflict
	}
	var role string
	if err = tx.QueryRowContext(ctx, `SELECT json_extract(document,'$.role') FROM messages WHERE id=?`, turn.MessageID).Scan(&role); err != nil {
		return err
	}
	if role != "user" {
		return ErrConflict
	}
	if command.Action == "insert" {
		_, err = tx.ExecContext(ctx, `UPDATE turns SET document=json_set(document,'$.queuePriority',?) WHERE id=?`, priority, turn.ID)
	}
	return err
}
