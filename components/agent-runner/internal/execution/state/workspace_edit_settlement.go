package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

// CheckWorkspaceResource 不更新根事实；恢复时不可把新根覆盖到旧命令的来源上。
func (s *Store) CheckWorkspaceResource(ctx context.Context, value WorkspaceResource) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	return checkWorkspaceResource(ctx, tx, value)
}

func checkWorkspaceResource(ctx context.Context, tx *sql.Tx, value WorkspaceResource) error {
	old, err := readWorkspaceResource(ctx, tx, value.ID)
	if err != nil {
		return err
	}
	if old.Path != value.Path || old.Identity != value.Identity || old.Generation != value.Generation || old.SourceFence != value.SourceFence {
		return editFailure("source_changed")
	}
	return nil
}

// SealWorkspaceFile 由持有 applier 排他锁的 authority 调用。缺失请求被持久封存，
// 迟到的原 POST 即使随后到达，也只能命中此 tombstone，不能再执行磁盘动作。
func (s *Store) SealWorkspaceFile(ctx context.Context, resource WorkspaceResource, request, holder, scope string, now time.Time) (WorkspaceFileReceipt, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return WorkspaceFileReceipt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = checkWorkspaceResource(ctx, tx, resource); err != nil {
		return WorkspaceFileReceipt{}, err
	}
	existing, err := readWorkspaceReceipt(ctx, tx, resource.ID, request)
	if err == nil {
		if existing.HolderID != holder {
			return existing, editFailure("forbidden")
		}
		if existing.Generation != resource.Generation || existing.SourceFence != "" && existing.SourceFence != resource.SourceFence {
			return existing, editFailure("source_changed")
		}
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return existing, err
	}
	intent, err := json.Marshal(struct{ Scope string }{scope})
	if err != nil {
		return existing, err
	}
	sealed := WorkspaceFileReceipt{ResourceID: resource.ID, RequestID: request, HolderID: holder, Generation: resource.Generation, SourceFence: resource.SourceFence, Intent: intent, Phase: workspaceedit.PhaseRejected, Resolved: true, CreatedAt: now, UpdatedAt: now}
	sealed.Result = workspaceedit.FileEditResult{RequestID: request, ResourceID: resource.ID, Phase: workspaceedit.PhaseRejected, Code: "not_started", UpdatedAt: now}
	if err = putWorkspaceReceipt(ctx, tx, sealed); err != nil {
		return sealed, err
	}
	return sealed, tx.Commit()
}
