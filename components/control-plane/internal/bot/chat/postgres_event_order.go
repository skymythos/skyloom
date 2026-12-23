package workspaceagent

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// beginTurnEvent 只交付已锁定真实归属 Conversation 的事务。
// 首锁失败由本函数回滚，调用者接续原租约、Job 和 Turn 校验。
func (r *PostgresRepository) beginTurnEvent(ctx context.Context, turn string) (pgx.Tx, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if err = lockPostgresTurnEventConversation(ctx, tx, turn); err != nil {
		_ = tx.Rollback(ctx)
		if errors.Is(err, ErrNotFound) {
			err = ErrLeaseLost
		}
		return nil, err
	}
	return tx, nil
}

// 同会话事件必须先锁 Conversation，再锁 Job、Turn 或 Proposal，并持有至提交。
// identity 仅保证分配递增；该行锁使本会话的分配顺序同时成为提交顺序。
// NO KEY UPDATE 与 Accept 的 UPDATE 互斥，同时允许外键的 KEY SHARE 检查。
func lockPostgresEventConversation(ctx context.Context, tx pgx.Tx, conversation string) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM workspace_chat_conversations WHERE id=$1 FOR NO KEY UPDATE`, conversation).Scan(&id)
	return pgHistoryNotFound(err)
}

// Turn 归属不可变；先无锁定位，随后在取得 Conversation 锁后由调用者保留原权威校验。
func lockPostgresTurnEventConversation(ctx context.Context, tx pgx.Tx, turn string) error {
	var conversation string
	if err := tx.QueryRow(ctx, `SELECT conversation_id FROM workspace_agent_turns WHERE id=$1`, turn).Scan(&conversation); err != nil {
		return pgHistoryNotFound(err)
	}
	return lockPostgresEventConversation(ctx, tx, conversation)
}

func lockPostgresProposalEventConversation(ctx context.Context, tx pgx.Tx, proposal, user, workspace string) error {
	query := `SELECT conversation_id FROM workspace_agent_action_proposals WHERE id=$1`
	args := []any{proposal}
	if user != "" {
		query += ` AND user_id=$2 AND workspace_id=$3`
		args = append(args, user, workspace)
	}
	var conversation string
	if err := tx.QueryRow(ctx, query, args...).Scan(&conversation); err != nil {
		return pgHistoryNotFound(err)
	}
	return lockPostgresEventConversation(ctx, tx, conversation)
}
