package agentconversation

import (
	"context"
	"database/sql"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Server) waitStoppedTurn(ctx context.Context, request api.Request) (api.TurnStopped, error) {
	turn, err := s.terminalTurn(ctx, request)
	if err != nil {
		return api.TurnStopped{}, err
	}
	if personalChatTurn(turn) && !turn.ExecutionStopped {
		// This execution belongs to the paired device. An absent local
		// process is not evidence that a cancellation reached that device.
		return api.TurnStopped{}, ErrActive
	}
	if err = s.WaitTurnStopped(ctx, turn.ID); err != nil {
		return api.TurnStopped{}, err
	}
	if err = s.store.recordTurnStopped(ctx, turn); err != nil {
		return api.TurnStopped{}, err
	}
	return api.TurnStopped{WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID, TurnID: turn.ID, RuntimeGeneration: s.generation, Status: turn.Status, Stopped: true}, nil
}

func (s *Server) terminalTurn(ctx context.Context, request api.Request) (api.Turn, error) {
	if !validTurnExecutionRequest(request) {
		return api.Turn{}, ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Turn{}, err
	}
	defer func() { _ = tx.Rollback() }()
	_, turn, err := s.scopedExecutionTurn(ctx, tx, request)
	if err != nil {
		return api.Turn{}, err
	}
	switch turn.Status {
	case "succeeded", "failed", "canceled", "yielded":
		return turn, tx.Commit()
	default:
		return api.Turn{}, ErrConflict
	}
}

// recordTurnStopped 只在运行协程退出证明之后写入，取消受理本身不算停止。
func (s *Store) recordTurnStopped(ctx context.Context, turn api.Turn) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := s.turn(ctx, tx, turn.WorkspaceID, turn.ConversationID, turn.ID)
	if err != nil {
		return err
	}
	if current.ExecutionGeneration != turn.ExecutionGeneration || current.Status != turn.Status {
		return ErrConflict
	}
	if current.ExecutionStopped {
		return nil
	}
	now := time.Now().UTC()
	current.ExecutionStopped = true
	current.StoppedAt = &now
	current.Revision++
	event := api.Event{TurnID: current.ID, Sequence: current.NextEventSequence,
		Type: "turn.stopped", Data: encode(map[string]string{"status": current.Status}), OccurredAt: now}
	current.NextEventSequence++
	if _, err = appendEvent(ctx, tx, current.ConversationID, event); err != nil {
		return err
	}
	if current.Status == "canceled" {
		if err = s.recordThreadReceipt(ctx, tx, current, "canceled", "Thread 执行已取消。", event.Sequence); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(current), turn.ID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) recordCanceledAfterExit(ctx context.Context, request native.RunRequest) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	turn, err := s.turn(ctx, tx, request.WorkspaceID, request.ConversationID, request.TurnID)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if turn.Status != "canceled" || turn.ExecutionStopped {
		return nil
	}
	return s.recordTurnStopped(ctx, turn)
}
