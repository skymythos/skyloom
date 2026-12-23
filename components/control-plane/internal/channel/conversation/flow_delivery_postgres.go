package conversation

import (
	"context"
	"encoding/json"
	"strings"
)

// flowCompletionOutboxSQL 按 Run ID 读取编排结果的发件箱行。表达式与
// lark_channel_outbox_flow_run_idx 一致；Run ID 不含冒号，所以最后一段就是 Run ID。
const flowCompletionOutboxSQL = `SELECT id,dedupe_key,kind,payload,state,attempts,available_at,lease_owner,lease_token,lease_until,last_error,created_at,updated_at,delivered_at,dead_lettered_at
FROM lark_channel_outbox
WHERE kind='flow.completed' AND ((substring(dedupe_key from '[^:]*$')=$1 AND $2::bigint=1) OR substring(dedupe_key from '[^:]*:[^:]*$')=$1||':g'||$2::text)
ORDER BY created_at DESC`

// FlowCompletionOutbox 返回工作区中一个 Run 的群消息发件箱行。同一个 Run 在多个
// 租户下各有一行时，返回最近入队的一行。没有入队时返回 ErrNotFound。
func (repository *PostgresRepository) FlowCompletionOutbox(ctx context.Context, workspaceID, runID string) (Outbox, error) {
	return repository.FlowCompletionOutboxAtGeneration(ctx, workspaceID, runID, 1)
}

// FlowCompletionOutboxAtGeneration 不将上一次执行的投递状态当作本次恢复的结果。
func (repository *PostgresRepository) FlowCompletionOutboxAtGeneration(ctx context.Context, workspaceID, runID string, generation uint64) (Outbox, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" || strings.TrimSpace(workspaceID) == "" {
		return Outbox{}, ErrInvalid
	}
	rows, err := repository.pool.Query(ctx, flowCompletionOutboxSQL, runID, generation)
	if err != nil {
		return Outbox{}, err
	}
	defer rows.Close()
	for rows.Next() {
		outbox, scanErr := scanOutbox(rows)
		if scanErr != nil {
			return Outbox{}, scanErr
		}
		var payload outboxPayload
		if json.Unmarshal(outbox.Payload, &payload) == nil && payload.WorkspaceID == workspaceID {
			return outbox, nil
		}
	}
	if err = rows.Err(); err != nil {
		return Outbox{}, err
	}
	return Outbox{}, ErrNotFound
}
