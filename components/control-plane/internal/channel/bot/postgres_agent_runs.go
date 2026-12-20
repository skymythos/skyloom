package botchannel

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// AgentRunCardWindow 是运行卡自动刷新的期限；与 CardKit 卡片实体的有效期一致。
const AgentRunCardWindow = 14 * 24 * time.Hour

// ListOpenAgentRunCards 按回复 ID 顺序返回一个渠道中运行尚未结束、仍在刷新期限内的运行卡，
// 从 after 之后开始。调用方逐页扫描，读到不足一页时从头开始，所以长期不变的卡片不会挡住其他卡片。
func (s *PostgresStore) ListOpenAgentRunCards(ctx context.Context, provider, tenantID, after string, now time.Time, limit int) ([]Reply, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,event,session,text,reply_to,threaded,attempts,lease_token,streaming,revision,delivery,external_message_id,view,plain_text FROM lark_bot_replies
WHERE provider=$1 AND tenant_id=$2 AND id>$3 AND updated_at>$4 AND view ? 'agentRun' AND COALESCE(view->'agentRun'->>'terminal', 'false') <> 'true'
ORDER BY id LIMIT $5`, provider, tenantID, after, now.Add(-AgentRunCardWindow), limit)
	if err != nil {
		return nil, fmt.Errorf("list open agent run cards: %w", err)
	}
	defer rows.Close()
	var cards []Reply
	for rows.Next() {
		card, err := scanReply(rows)
		if err != nil {
			return nil, fmt.Errorf("scan agent run card: %w", err)
		}
		cards = append(cards, card)
	}
	return cards, rows.Err()
}

// EnqueueOperation 登记一个不由入站消息产生的后台操作任务。相同任务 ID 只登记一次，
// 所以重复扫描不会重复刷新同一状态。
func (s *PostgresStore) EnqueueOperation(ctx context.Context, job Job) error {
	if job.Execution == nil || !job.Execution.Operation || job.Snapshot == nil {
		return errors.New("bot operation job needs an operation execution and a session snapshot")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin bot operation enqueue: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = insertFollowup(ctx, tx, job, time.Now().UTC()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// AgentRunRefreshJob 由已投递的运行卡派生一次刷新任务。任务 ID 由卡片与运行摘要派生，
// 同一摘要只刷新一次；任务沿用卡片的原事件、会话与回复位置，由后端按卡片所有人重新鉴权。
func AgentRunRefreshJob(card Reply, digest string, now time.Time) (Job, bool) {
	if card.Session == nil || card.View == nil || card.View.AgentRun == nil {
		return Job{}, false
	}
	view := card.View.AgentRun
	execution := &Execution{Kind: AgentRunRefreshOperation, ID: view.RunID, WorkspaceID: view.WorkspaceID, StartedAt: now, Operation: true}
	snapshot := *card.Session
	return Job{ID: stableID("agent-run-refresh", card.ID+"\x00"+digest), Event: card.Event, Snapshot: &snapshot, Execution: execution, ReplyTo: card.ReplyTo, Threaded: card.Threaded}, true
}
