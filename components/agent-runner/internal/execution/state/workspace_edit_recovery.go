package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

// RecoverWorkspaceFiles 必须在根目录 owner 已取得、旧 applier 已证明停止后调用。
// reserved/applying 均保留不确定，applied 已有持久落盘证据；恢复只结算收据，绝不重放。
func (s *Store) RecoverWorkspaceFiles(ctx context.Context, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	values, err := readPendingWorkspaceFiles(ctx, tx)
	if err != nil {
		return err
	}
	for _, receipt := range values {
		switch receipt.Phase {
		case workspaceedit.PhaseReserved, workspaceedit.PhaseApplying:
			receipt.Phase, receipt.WasUnknown = workspaceedit.PhaseUnknown, true
		case workspaceedit.PhaseApplied:
			receipt.Phase = workspaceedit.PhaseCompleted
		}
		receipt.UpdatedAt, receipt.Result.UpdatedAt, receipt.Result.Phase = now, now, receipt.Phase
		if err = putWorkspaceReceipt(ctx, tx, receipt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func readPendingWorkspaceFiles(ctx context.Context, tx *sql.Tx) ([]WorkspaceFileReceipt, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM workspace_file_receipts WHERE resolved=0 AND phase IN ('reserved','applying','applied','unknown')`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var values []WorkspaceFileReceipt
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var receipt WorkspaceFileReceipt
		if err = json.Unmarshal(raw, &receipt); err != nil {
			return nil, err
		}
		values = append(values, receipt)
	}
	return values, rows.Err()
}
