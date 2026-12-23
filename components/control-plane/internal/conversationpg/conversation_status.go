package conversationpg

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

const pgListConversationStatusesSQL = `
WITH turn_stats AS (
	SELECT
		conversation_id,
		COUNT(*) FILTER (WHERE status IN ('queued','running','waiting','waiting_permission','waiting_question')) AS active_count,
		COUNT(*) FILTER (WHERE status = 'running') AS running_count,
		COUNT(*) FILTER (WHERE status = 'queued') AS queued_count,
		COUNT(*) FILTER (WHERE status IN ('waiting','waiting_question')) AS waiting_input_count,
		COUNT(*) FILTER (WHERE status = 'waiting_permission') AS waiting_approval_count
	FROM ac_turns
	WHERE user_id = $1 AND workspace_id = $2
	GROUP BY conversation_id
),
latest_turn AS (
	SELECT DISTINCT ON (conversation_id)
		conversation_id,
		status
	FROM ac_turns
	WHERE user_id = $1 AND workspace_id = $2
	ORDER BY conversation_id, updated_at DESC, id DESC
),
pending_proposals AS (
	SELECT
		parent_id AS conversation_id,
		COUNT(*) AS pending_count
	FROM ac_auxiliary_records
	WHERE user_id = $1
	  AND workspace_id = $2
	  AND table_kind = 'proposal'
	  AND parent_id <> ''
	  AND COALESCE(document->>'status', '') = 'pending'
	GROUP BY parent_id
)
SELECT
	COALESCE(ts.conversation_id, pp.conversation_id) AS conversation_id,
	COALESCE(ts.active_count, 0),
	COALESCE(ts.running_count, 0),
	COALESCE(ts.queued_count, 0),
	COALESCE(ts.waiting_input_count, 0),
	COALESCE(ts.waiting_approval_count, 0),
	COALESCE(pp.pending_count, 0),
	COALESCE(lt.status, '')
FROM turn_stats ts
LEFT JOIN latest_turn lt ON lt.conversation_id = ts.conversation_id
FULL OUTER JOIN pending_proposals pp ON pp.conversation_id = ts.conversation_id`

// ListConversationStatuses 在单次查询中按会话聚合轮次活跃态、最近轮次状态与待审批提案数。
func (s *PostgresStore) ListConversationStatuses(ctx context.Context, userID, workspaceID string) (map[string]ConversationStatusSummary, error) {
	rows, err := s.pool.Query(ctx, pgListConversationStatusesSQL, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]ConversationStatusSummary)
	for rows.Next() {
		var item ConversationStatusSummary
		if err := rows.Scan(
			&item.ConversationID,
			&item.ActiveTurnCount,
			&item.RunningTurnCount,
			&item.QueuedTurnCount,
			&item.WaitingInputCount,
			&item.WaitingApprovalCount,
			&item.PendingProposalCount,
			&item.LastTurnStatus,
		); err != nil {
			return nil, err
		}
		out[item.ConversationID] = item
	}
	return out, rows.Err()
}

// ListConversationStatuses 聚合目标工作区内各会话的活跃轮次、待处理提案与最近轮次状态。
func (m *MemoryStore) ListConversationStatuses(_ context.Context, userID, workspaceID string) (map[string]ConversationStatusSummary, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make(map[string]ConversationStatusSummary)
	m.collectMemoryTurnStatuses(userID, workspaceID, out)
	m.collectMemoryPendingProposals(userID, workspaceID, out)
	return out, nil
}

type memoryTurnAnchor struct {
	updatedAt time.Time
	id        string
}

func (m *MemoryStore) collectMemoryTurnStatuses(userID, workspaceID string, out map[string]ConversationStatusSummary) {
	latest := make(map[string]memoryTurnAnchor)
	for _, t := range m.turns {
		if t.UserID != userID || t.WorkspaceID != workspaceID {
			continue
		}
		conv, ok := m.conversations[scopedKey(userID, t.ConversationID)]
		if !ok || conv.Deleted {
			continue
		}
		summary := out[t.ConversationID]
		accumulateMemoryTurnStatus(t, &summary, latest)
		out[t.ConversationID] = summary
	}
}

func accumulateMemoryTurnStatus(t Turn, summary *ConversationStatusSummary, latest map[string]memoryTurnAnchor) {
	summary.ConversationID = t.ConversationID
	if IsActiveStatus(t.Status) {
		summary.ActiveTurnCount++
	}
	switch t.Status {
	case "running":
		summary.RunningTurnCount++
	case "queued":
		summary.QueuedTurnCount++
	case "waiting", "waiting_question":
		summary.WaitingInputCount++
	case "waiting_permission":
		summary.WaitingApprovalCount++
	}
	prev, hasPrev := latest[t.ConversationID]
	if !hasPrev || t.UpdatedAt.After(prev.updatedAt) || (t.UpdatedAt.Equal(prev.updatedAt) && t.ID > prev.id) {
		latest[t.ConversationID] = memoryTurnAnchor{updatedAt: t.UpdatedAt, id: t.ID}
		summary.LastTurnStatus = t.Status
	}
}

func (m *MemoryStore) collectMemoryPendingProposals(userID, workspaceID string, out map[string]ConversationStatusSummary) {
	for _, rec := range m.auxiliary {
		if rec.UserID != userID || rec.WorkspaceID != workspaceID || rec.TableKind != "proposal" || strings.TrimSpace(rec.ParentID) == "" {
			continue
		}
		var doc struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(rec.Document, &doc) != nil || doc.Status != "pending" {
			continue
		}
		summary := out[rec.ParentID]
		summary.ConversationID = rec.ParentID
		summary.PendingProposalCount++
		out[rec.ParentID] = summary
	}
}
