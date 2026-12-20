package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func readWorkspaceReceipt(ctx context.Context, tx *sql.Tx, resource, request string) (WorkspaceFileReceipt, error) {
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT document FROM workspace_file_receipts WHERE resource=? AND request=?`, resource, request).Scan(&raw); err != nil {
		return WorkspaceFileReceipt{}, err
	}
	var receipt WorkspaceFileReceipt
	err := json.Unmarshal(raw, &receipt)
	return receipt, err
}

func putWorkspaceReceipt(ctx context.Context, tx *sql.Tx, receipt WorkspaceFileReceipt) error {
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO workspace_file_receipts(resource,request,digest,phase,resolved,document) VALUES(?,?,?,?,?,?) ON CONFLICT(resource,request) DO UPDATE SET phase=excluded.phase,resolved=excluded.resolved,document=excluded.document`, receipt.ResourceID, receipt.RequestID, receipt.Digest, receipt.Phase, receipt.Resolved, raw)
	return err
}

// ReserveWorkspaceFile 先核对同 ID 的持久意图和授权主体，再验证新命令的根来源。
// HolderID 必须由已授权用户与 client 生成；grant/fence 只为旧调用方保留，不构成准入条件。
// created=false 时禁止再次触盘，调用方只能返回已有回执或进入自动核对。
func (s *Store) ReserveWorkspaceFile(ctx context.Context, value WorkspaceFileReceipt, _, source string, now time.Time) (receipt WorkspaceFileReceipt, created bool, err error) {
	if value.ResourceID == "" || value.RequestID == "" || value.Digest == "" || value.HolderID == "" {
		return receipt, false, editFailure("invalid")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return receipt, false, err
	}
	defer func() { _ = tx.Rollback() }()
	receipt, exists, err := existingWorkspaceReceipt(ctx, tx, value, source)
	if err != nil {
		return receipt, false, err
	}
	if exists {
		return receipt, false, nil
	}
	if err = validateWorkspaceCommand(ctx, tx, value, source); err != nil {
		return receipt, false, err
	}
	value.SourceFence = source
	value.Phase, value.CreatedAt, value.UpdatedAt = workspaceedit.PhaseReserved, now, now
	value.Result = workspaceedit.FileEditResult{ResourceID: value.ResourceID, RequestID: value.RequestID, Phase: value.Phase, UpdatedAt: now}
	if err = putWorkspaceReceipt(ctx, tx, value); err != nil {
		return receipt, false, err
	}
	return value, true, tx.Commit()
}

func existingWorkspaceReceipt(ctx context.Context, tx *sql.Tx, value WorkspaceFileReceipt, source string) (WorkspaceFileReceipt, bool, error) {
	receipt, err := readWorkspaceReceipt(ctx, tx, value.ResourceID, value.RequestID)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkspaceFileReceipt{}, false, nil
	}
	if err != nil {
		return WorkspaceFileReceipt{}, false, err
	}
	if receipt.Digest != value.Digest || receipt.HolderID != value.HolderID || receipt.Generation != value.Generation {
		return receipt, false, editFailure("request_id_conflict")
	}
	if receipt.SourceFence != "" {
		if receipt.SourceFence != source {
			return receipt, false, editFailure("source_changed")
		}
	} else if err = validateWorkspaceCommand(ctx, tx, value, source); err != nil {
		// 旧收据没有来源字段，只能使用同代次且不可变的资源绑定核对。
		return receipt, false, err
	}
	return receipt, true, nil
}

func validateWorkspaceCommand(ctx context.Context, tx *sql.Tx, receipt WorkspaceFileReceipt, source string) error {
	resource, err := readWorkspaceResource(ctx, tx, receipt.ResourceID)
	if err != nil {
		return err
	}
	if source == "" || resource.Generation != receipt.Generation || resource.SourceFence != source {
		return editFailure("source_changed")
	}
	return nil
}

// QueryWorkspaceFile 返回原始回执。unknown 即使随后被用户接纳，也保留原 phase。
func (s *Store) QueryWorkspaceFile(ctx context.Context, resource, request, holder string) (WorkspaceFileReceipt, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return WorkspaceFileReceipt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	receipt, err := readWorkspaceReceipt(ctx, tx, resource, request)
	if err == nil && receipt.HolderID != holder {
		err = editFailure("forbidden")
	}
	return receipt, err
}

func validWorkspaceTransition(from, to string) bool {
	switch from {
	case workspaceedit.PhaseReserved:
		return to == workspaceedit.PhaseApplying || to == workspaceedit.PhaseRejected
	case workspaceedit.PhaseApplying:
		return to == workspaceedit.PhaseApplying || to == workspaceedit.PhaseApplied || to == workspaceedit.PhaseUnknown
	case workspaceedit.PhaseApplied:
		return to == workspaceedit.PhaseCompleted
	case workspaceedit.PhaseUnknown:
		return to == workspaceedit.PhaseUnknown
	}
	return false
}

// AdvanceWorkspaceFile 只接受预期 phase 的 CAS。磁盘操作失败后必须先持久 unknown，不能重放。
func (s *Store) AdvanceWorkspaceFile(ctx context.Context, value WorkspaceFileReceipt, expected string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	old, err := readWorkspaceReceipt(ctx, tx, value.ResourceID, value.RequestID)
	if err != nil {
		return err
	}
	if old.Phase != expected || old.Digest != value.Digest || !sameWorkspaceReceiptOwner(old, value) || !validWorkspaceTransition(expected, value.Phase) {
		return editFailure("receipt_stale")
	}
	value.CreatedAt, value.UpdatedAt = old.CreatedAt, now
	value.WasUnknown = old.WasUnknown || value.Phase == workspaceedit.PhaseUnknown
	value.Result.Phase, value.Result.UpdatedAt = value.Phase, now
	if err = putWorkspaceReceipt(ctx, tx, value); err != nil {
		return err
	}
	return tx.Commit()
}

// sameWorkspaceReceiptOwner 防止 CAS 在状态推进时替换原授权主体或根来源。
func sameWorkspaceReceiptOwner(old, value WorkspaceFileReceipt) bool {
	return old.HolderID == value.HolderID && old.Generation == value.Generation && old.SourceFence == value.SourceFence
}
