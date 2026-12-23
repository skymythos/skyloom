package agentconversation

import (
	"context"
	"database/sql"
	"errors"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// recordDispatchStoppedAfterExit 仅在本次执行协程完成清理后记录已停止，重启恢复不伪造该证据。
func (s *Store) recordDispatchStoppedAfterExit(ctx context.Context, request native.RunRequest) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT id FROM project_dispatch_records WHERE workspace=? AND json_extract(document,'$.operation.turnId')=?`, request.WorkspaceID, request.TurnID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	turn, err := s.turn(ctx, tx, request.WorkspaceID, request.ConversationID, request.TurnID)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if turn.Status != "succeeded" && turn.Status != "failed" && turn.Status != "canceled" {
		return nil
	}
	return s.recordTurnStopped(ctx, turn)
}
