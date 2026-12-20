package workspaceagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
)

type toolActivityData struct {
	CallID     string `json:"callId"`
	ToolName   string `json:"toolName"`
	Status     string `json:"status"`
	DurationMS *int64 `json:"durationMs,omitempty"`
}

func validToolActivity(event Event) bool {
	if event.Type != EventToolActivity || len(event.Data) == 0 || len(event.Data) > 2048 || !json.Valid(event.Data) {
		return false
	}
	var data toolActivityData
	decoder := json.NewDecoder(bytes.NewReader(event.Data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&data) != nil {
		return false
	}
	return data.CallID != "" && data.CallID == strings.TrimSpace(data.CallID) && len(data.CallID) <= 512 && data.ToolName != "" && data.ToolName == strings.TrimSpace(data.ToolName) && len(data.ToolName) <= 256 && (data.Status == "running" || data.Status == "completed" || data.Status == "failed") && (data.DurationMS == nil || *data.DurationMS >= 0)
}

func (r *PostgresRepository) AppendToolActivity(ctx context.Context, lease Lease, event Event) error {
	if r == nil || r.pool == nil || !validToolActivity(event) {
		return ErrInvalid
	}
	tx, err := r.beginTurnEvent(ctx, lease.Turn.ID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	locked, err := scanJob(tx.QueryRow(ctx, "SELECT "+jobColumns+` FROM workspace_agent_turn_jobs WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp() FOR UPDATE`, lease.Job.RunID, lease.Job.LeaseToken))
	if errors.Is(err, ErrJobUnavailable) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if locked.TurnID != lease.Turn.ID {
		return ErrLeaseLost
	}
	// Cancel 先锁 Turn；活动写入不能持有 Job 等待它，避免与取消形成锁环。
	// 竞争时放弃非关键活动，执行与取消仍使用原有合同。
	var lockedTurn string
	if err = tx.QueryRow(ctx, `SELECT id FROM workspace_agent_turns WHERE id=$1 AND status='running' FOR UPDATE NOWAIT`, lease.Turn.ID).Scan(&lockedTurn); err != nil {
		return err
	}
	// 仅分配事件序号；不改变执行 revision、checkpoint、租约或终态。
	var sequence uint64
	err = tx.QueryRow(ctx, `UPDATE workspace_agent_turns SET next_event_sequence=next_event_sequence+1 WHERE id=$1 AND status='running' RETURNING next_event_sequence`, lease.Turn.ID).Scan(&sequence)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) VALUES($1,$2,$3,$4,clock_timestamp())`, lease.Turn.ID, sequence, event.Type, event.Data); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
