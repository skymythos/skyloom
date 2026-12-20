package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	run "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

// RecordToolCall 在同一事务内检查写入者和 Attempt，再合并 ACP 的部分更新。
// 例如 A/session1/call1 的结果只更新 A；旧代次或已结束的 Attempt 返回冲突，不写入。
func (s *Store) RecordToolCall(ctx context.Context, fence run.Fence, attempt run.Attempt, patch run.ToolCall) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := loadJournalRun(ctx, tx, fence.RunID)
	if err != nil {
		return err
	}
	if err = checkFence(current, fence); err != nil {
		return err
	}
	if !activeToolAttempt(current, attempt, patch) {
		return ErrRunConflict
	}
	call, err := loadToolCall(ctx, tx, fence, attempt, patch)
	if err != nil {
		return err
	}
	mergeToolCall(&call, patch)
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sequence),0)+1 FROM run_tool_calls WHERE run_id=? AND runtime_generation=?`, fence.RunID, fence.RuntimeGeneration).Scan(&call.Sequence); err != nil {
		return err
	}
	raw, err := json.Marshal(call)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO run_tool_calls(run_id,id,runtime_generation,sequence,body) VALUES(?,?,?,?,?) ON CONFLICT(run_id,id) DO UPDATE SET sequence=excluded.sequence,body=excluded.body`, fence.RunID, call.ID, fence.RuntimeGeneration, call.Sequence, raw)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func activeToolAttempt(current run.Run, attempt run.Attempt, patch run.ToolCall) bool {
	if len(patch.SessionID) == 0 || len(patch.SessionID) > 4096 || len(patch.ToolCallID) == 0 || len(patch.ToolCallID) > 4096 {
		return false
	}
	for _, a := range current.Attempts {
		if a.ID == attempt.ID && a.NodeID == attempt.NodeID && a.Generation == current.ExecutionGeneration && a.Status == "running" {
			return true
		}
	}
	return false
}

func mergeToolCall(call *run.ToolCall, patch run.ToolCall) {
	if patch.Name != "" {
		call.Name = patch.Name
	}
	if patch.Kind != "" {
		call.Kind = patch.Kind
	}
	if call.StartedAt == nil && patch.StartedAt != nil {
		call.StartedAt = patch.StartedAt
	}
	// 终态不能被迟到的 pending/in_progress 更新降级；结果正文仍可补齐。
	if call.Status != "completed" && call.Status != "failed" && patch.Status != "" {
		call.Status = patch.Status
		call.FinishedAt = patch.FinishedAt
	}
	if patch.Input != nil {
		call.Input = patch.Input
	}
	if patch.Output != nil {
		call.Output = patch.Output
	}
	call.UpdatedAt = patch.UpdatedAt
}

// ToolCalls 返回当前 Sandbox 代次在 after 之后的修订，页大小固定且有界。
func (s *Store) ToolCalls(ctx context.Context, id string, runtime uint64, after uint64) (run.ToolSyncPage, error) {
	page := run.ToolSyncPage{Calls: []run.ToolCall{}, Next: after}
	rows, err := s.db.QueryContext(ctx, `SELECT body FROM run_tool_calls WHERE run_id=? AND runtime_generation=? AND sequence>? ORDER BY sequence LIMIT ?`, id, runtime, after, run.ToolSyncLimit+1)
	if err != nil {
		return page, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if len(page.Calls) == run.ToolSyncLimit {
			page.HasMore = true
			break
		}
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return page, err
		}
		var call run.ToolCall
		if err = json.Unmarshal(raw, &call); err != nil {
			return page, err
		}
		page.Calls = append(page.Calls, call)
		page.Next = call.Sequence
	}
	return page, rows.Err()
}

func loadToolCall(ctx context.Context, tx *sql.Tx, fence run.Fence, attempt run.Attempt, patch run.ToolCall) (run.ToolCall, error) {
	identity, _ := json.Marshal([3]string{attempt.ID, patch.SessionID, patch.ToolCallID})
	key := sha256.Sum256(identity)
	id := hex.EncodeToString(key[:])
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT body FROM run_tool_calls WHERE run_id=? AND id=?`, fence.RunID, id).Scan(&raw)
	call := run.ToolCall{ID: id, NodeID: attempt.NodeID, AttemptID: attempt.ID, Attempt: attempt.Number, Generation: attempt.Generation, RuntimeGeneration: fence.RuntimeGeneration, SessionID: patch.SessionID, ToolCallID: patch.ToolCallID, Status: "pending", ObservedAt: patch.UpdatedAt}
	if err == nil {
		if err = json.Unmarshal(raw, &call); err != nil {
			return call, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return call, err
	}
	return call, nil
}
