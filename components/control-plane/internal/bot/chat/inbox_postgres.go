package workspaceagent

import (
	"context"
	"encoding/json"
	"fmt"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// assistantInbox 直接查询当前 Owner 的 Assistant 事件与提案；只取最新轮次与有界结果，不加载逐会话历史。
func (r *PostgresRepository) assistantInbox(ctx context.Context, user, workspace string, q api.InboxQuery) (api.InboxBatch, error) {
	if r == nil || r.pool == nil || user == "" || workspace == "" || !q.Valid() {
		return api.InboxBatch{}, ErrInvalid
	}
	if len(q.ItemIDs) == 0 && q.Source == "skybot" {
		return api.InboxBatch{Items: []api.InboxItem{}}, nil
	}
	items := []api.InboxItem{}
	for _, kind := range q.Kinds() {
		part, err := r.assistantInboxKind(ctx, user, workspace, kind, q)
		if err != nil {
			return api.InboxBatch{}, err
		}
		items = append(items, part...)
	}
	return api.PageInbox(items, q), nil
}

func assistantInboxQuery(user, workspace, kind string, q api.InboxQuery) (string, []any) {
	key, created, raw, sourceTurn, sourceStatus := "'assistant-question:'||e.event_id::text", "e.occurred_at", "e.payload", "st.id", "st.status"
	active := `st.id=latest.id AND st.status='succeeded' AND e.event_id=(SELECT max(eq.event_id) FROM workspace_agent_events eq WHERE eq.turn_id=st.id AND eq.type='question.requested')`
	from := ` FROM workspace_agent_events e JOIN workspace_agent_turns st ON st.id=e.turn_id JOIN workspace_chat_conversations c ON c.id=st.conversation_id`
	where := ` AND e.type='question.requested'`
	if kind == "authorization" {
		key = "'assistant-proposal:'||p.id"
		created = "p.created_at"
		sourceTurn = "p.turn_id"
		sourceStatus = "p.status"
		active = "p.status='pending' AND st.id=latest.id AND st.status IN ('running','succeeded')"
		from = ` FROM workspace_agent_action_proposals p JOIN workspace_agent_turns st ON st.id=p.turn_id JOIN workspace_chat_conversations c ON c.id=p.conversation_id AND c.user_id=p.user_id AND c.workspace_id=p.workspace_id`
		where = ""
		raw = `jsonb_build_object('id',p.id,'conversationId',p.conversation_id,'turnId',p.turn_id,'workspaceId',p.workspace_id,'userId',p.user_id,'kind',p.kind,'summary',p.summary,'payload',p.payload,'status',p.status,'revision',p.revision,'decision',p.decision,'result',p.result,'createdAt',p.created_at,'updatedAt',p.updated_at,'decidedAt',p.decided_at,'appliedAt',p.applied_at)`
	}

	// 与原 continuation 合同一致：只有会话最后接受的 succeeded Turn 的最后一个问题，或最新有效 Turn 上的提案仍可处理。
	from += ` JOIN LATERAL (SELECT t.id,t.status,t.revision,t.failure_code,t.failure_message FROM workspace_agent_turns t JOIN workspace_agent_turn_jobs j ON j.turn_id=t.id WHERE t.conversation_id=c.id ORDER BY j.queue_sequence DESC LIMIT 1) latest ON true`
	stmt := `SELECT ` + key + `,c.id,c.title,` + created + `,` + raw + `,` + sourceTurn + `,` + sourceStatus + `,(` + active + `),latest.id,latest.status,latest.revision,COALESCE(latest.failure_code,''),COALESCE(latest.failure_message,'')` + from + ` WHERE c.user_id=$1 AND c.workspace_id=$2 AND c.conversation_type='assistant_chat' AND c.deleted_at IS NULL` + where
	args := []any{user, workspace}
	if len(q.ItemIDs) > 0 {
		stmt += ` AND (` + key + `)=ANY($3)`
		args = append(args, q.ItemIDs)
	} else {
		stmt += ` AND (` + active + `)`
		if q.Before != nil {
			stmt += ` AND (` + created + ` < $3 OR (` + created + ` = $3 AND (` + key + `) COLLATE "C" < $4))`
			args = append(args, q.Before.CreatedAt, q.Before.ID)
		}
	}
	limit := q.Limit + 1
	if len(q.ItemIDs) > 0 {
		limit = len(q.ItemIDs)
	}
	args = append(args, limit)
	stmt += fmt.Sprintf(` ORDER BY %s DESC,(%s) COLLATE "C" DESC LIMIT $%d`, created, key, len(args))
	return stmt, args
}

func (r *PostgresRepository) assistantInboxKind(ctx context.Context, user, workspace, kind string, q api.InboxQuery) ([]api.InboxItem, error) {
	if kind == "exception" {
		return []api.InboxItem{}, nil
	}
	stmt, args := assistantInboxQuery(user, workspace, kind, q)
	rows, err := r.pool.Query(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []api.InboxItem{}
	for rows.Next() {
		item := api.InboxItem{Source: "assistant", Kind: kind, State: "resolved"}
		var raw []byte
		var active bool
		if err = rows.Scan(&item.ID, &item.SourceRef.ConversationID, &item.Title, &item.CreatedAt, &raw, &item.SourceRef.TurnID, &item.SourceStatus, &active, &item.Followup.TurnID, &item.Followup.Status, &item.Followup.Revision, &item.Followup.FailureCode, &item.Followup.FailureMessage); err != nil {
			return nil, err
		}
		item, err = projectAssistantInbox(item, raw, active)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func projectAssistantInbox(item api.InboxItem, raw []byte, active bool) (api.InboxItem, error) {
	if active {
		item.State = "pending"
	}

	if item.Kind == "question" {
		var question api.InboxNativeQuestion
		if json.Unmarshal(raw, &question) != nil || question.ID == "" || question.Message == "" {
			return api.InboxItem{}, ErrInvalid
		}
		item.NativeQuestion = &question
		item.Summary = question.Message
		item.SourceRef.ResourceID = question.ID
	} else {
		var proposal ActionProposal
		if json.Unmarshal(raw, &proposal) != nil {
			return api.InboxItem{}, ErrInvalid
		}
		item.Proposal = raw
		item.Summary = proposal.Summary
		item.SourceRef.ResourceID = proposal.ID
	}
	return item, nil
}
