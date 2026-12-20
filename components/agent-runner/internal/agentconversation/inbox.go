package agentconversation

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// Inbox 跨会话直接查询权威 SQLite；不逐个读取会话历史，也不复制问题或执行状态。
func (s *Store) Inbox(ctx context.Context, workspace string, query api.InboxQuery) (api.InboxBatch, error) {
	if !validID(workspace) || !query.Valid() {
		return api.InboxBatch{}, ErrInvalid
	}
	if len(query.ItemIDs) == 0 && query.Source == "assistant" {
		return api.InboxBatch{Items: []api.InboxItem{}}, nil
	}
	if query.Source != "skybot" || len(query.ItemIDs) != 0 || s.journal == nil || s.journal.instance == "" {
		return s.readInbox(ctx, workspace, query)
	}
	before, err := readJournalCheckpoint(ctx, s.db)
	if err != nil {
		return api.InboxBatch{}, err
	}
	batch, err := s.readInbox(ctx, workspace, query)
	if err != nil {
		return api.InboxBatch{}, err
	}
	after, err := readJournalCheckpoint(ctx, s.db)
	if err != nil {
		return api.InboxBatch{}, err
	}
	if before == after && after.generation != "" && after.baseline >= 0 && after.applied >= after.baseline {
		batch.SnapshotVersion = "sqlite:" + s.journal.instance + ":" + after.generation + ":" + strconv.FormatInt(after.applied, 10)
	}
	return batch, nil
}

func (s *Store) readInbox(ctx context.Context, workspace string, query api.InboxQuery) (api.InboxBatch, error) {
	var items []api.InboxItem
	for _, kind := range query.Kinds() {
		part, err := s.inboxKind(ctx, workspace, kind, query)
		if err != nil {
			return api.InboxBatch{}, err
		}
		items = append(items, part...)
	}
	if query.Includes("skybot", "authorization") {
		permissions, err := s.inboxPermissions(ctx, workspace, query)
		if err != nil {
			return api.InboxBatch{}, err
		}
		items = append(items, permissions...)
	}
	return api.PageInbox(items, query), nil
}

func inboxKindQuery(workspace, kind string, query api.InboxQuery) (string, []any) {
	table, prefix, created := "user_questions", "skybot-question:", "x.created_at"
	turnExpr := "COALESCE(NULLIF(json_extract(x.document,'$.parentTurnId'),''),x.turn)"
	active := "x.state IN ('pending','timed_out') AND t.status<>'canceled' AND NOT (t.status='failed' AND json_extract(t.document,'$.failureCode')='agent_execution_timeout') AND (x.wait_state='waiting' OR t.ordinal=(SELECT max(latest.ordinal) FROM turns latest WHERE latest.conversation=c.id))"
	condition := ""
	if kind == "authorization" {
		table = "collaboration"
		prefix = "skybot-proposal:"
		created = inboxTimeSQL("json_extract(x.document,'$.createdAt')")
		turnExpr = "json_extract(x.document,'$.turnId')"
		active = "json_extract(x.document,'$.status')='pending' AND t.status IN ('running','succeeded') AND t.ordinal=(SELECT max(latest.ordinal) FROM turns latest WHERE latest.conversation=c.id)"
		condition = " AND x.kind='proposal'"
	}
	// 最新轮次由会话 ordinal 索引定位；只读取这一轮的状态文档，并按来源 Turn 存活判定待处理状态。
	stmt := `SELECT x.document,c.document,(SELECT latest.document FROM turns latest WHERE latest.conversation=c.id ORDER BY latest.ordinal DESC LIMIT 1),(` + active + `) FROM ` + table + ` x JOIN conversations c ON c.id=x.conversation JOIN turns t ON t.id=` + turnExpr + ` AND t.conversation=c.id WHERE c.workspace=? AND c.deleted=0` + condition
	args := []any{workspace}
	if kind == "question" {
		stmt += " AND x.workspace=?"
		args = append(args, workspace)
	}
	if len(query.ItemIDs) > 0 {
		stmt = strings.Join([]string{stmt, " AND (? || x.id) IN (", strings.TrimSuffix(strings.Repeat("?,", len(query.ItemIDs)), ","), ")"}, "")
		args = append(args, prefix)
		for _, id := range query.ItemIDs {
			args = append(args, id)
		}
	} else {
		stmt += " AND (" + active + ")"
		if query.Before != nil {
			stmt += " AND (" + created + " < ? OR (" + created + " = ? AND (? || x.id) < ?))"
			at := query.Before.CreatedAt.UnixNano()
			args = append(args, at, at, prefix, query.Before.ID)
		}
	}
	stmt += " ORDER BY " + created + " DESC,x.id DESC LIMIT ?"
	limit := query.Limit + 1
	if len(query.ItemIDs) > 0 {
		limit = len(query.ItemIDs)
	}
	args = append(args, limit)
	return stmt, args
}

func (s *Store) inboxKind(ctx context.Context, workspace, kind string, query api.InboxQuery) ([]api.InboxItem, error) {
	stmt, args := inboxKindQuery(workspace, kind, query)
	rows, err := s.db.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []api.InboxItem{}
	for rows.Next() {
		var raw, conversationRaw, turnRaw []byte
		var active bool
		if err = rows.Scan(&raw, &conversationRaw, &turnRaw, &active); err != nil {
			return nil, err
		}
		item, err := s.inboxStoredItem(workspace, kind, raw, conversationRaw, turnRaw, active)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	return s.restoreLegacyInboxQuestions(ctx, workspace, items)
}

// restoreLegacyInboxQuestions 沿用原 GetQuestion 的历史超时迁移；仅处理本页候选，正常列表不额外读取逐问题状态。
func (s *Store) restoreLegacyInboxQuestions(ctx context.Context, workspace string, items []api.InboxItem) ([]api.InboxItem, error) {
	for i := range items {
		item := &items[i]
		if item.Question == nil || item.Question.State != uq.StateTimedOut {
			continue
		}
		wasPending := item.State == "pending"
		question, err := s.GetQuestion(ctx, workspace, item.SourceRef.ConversationID, item.Question.ID)
		if err != nil {
			return nil, err
		}
		item.Question = &question
		item.SourceStatus = question.State
		if question.State != uq.StatePending || !wasPending {
			item.State = "resolved"
		}
	}
	return items, nil
}

func (s *Store) inboxStoredItem(workspace, kind string, raw, conversationRaw, turnRaw []byte, active bool) (api.InboxItem, error) {
	conversation, turn, err := s.inboxConversationState(workspace, conversationRaw, turnRaw)
	if err != nil {
		return api.InboxItem{}, err
	}
	item := api.InboxItem{Source: "skybot", Kind: kind, Title: conversation.Title, State: "pending", Followup: api.InboxFollowup{TurnID: turn.ID, Status: turn.Status, Revision: turn.Revision, FailureCode: turn.FailureCode, FailureMessage: turn.FailureMessage}}
	if kind == "question" {
		return s.inboxQuestionItem(item, conversation, workspace, raw, active)
	}
	return s.inboxProposalItem(item, conversation, workspace, raw, active)
}

func (s *Store) inboxQuestionItem(item api.InboxItem, conversation api.Conversation, workspace string, raw []byte, active bool) (api.InboxItem, error) {
	var question uq.Question
	if json.Unmarshal(raw, &question) != nil || question.UserID != s.owner || question.WorkspaceID != workspace || question.ConversationID != conversation.ID {
		return api.InboxItem{}, ErrForbidden
	}
	item.ID = "skybot-question:" + question.ID
	item.Question = &question
	item.Summary = question.Message
	item.CreatedAt = question.CreatedAt
	item.SourceStatus = question.State
	item.SourceRef = api.InboxSourceRef{ResourceID: question.ID, ConversationID: conversation.ID, TurnID: question.ParentTurnID}
	if item.SourceRef.TurnID == "" {
		item.SourceRef.TurnID = question.TurnID
	}
	if question.State != uq.StatePending || !active {
		item.State = "resolved"
	}
	return item, nil
}

func (s *Store) inboxProposalItem(item api.InboxItem, conversation api.Conversation, workspace string, raw []byte, active bool) (api.InboxItem, error) {
	var proposal struct {
		ID, UserID, WorkspaceID, ConversationID, TurnID, Summary, Status string
		CreatedAt                                                        time.Time
	}
	if json.Unmarshal(raw, &proposal) != nil || proposal.UserID != s.owner || proposal.WorkspaceID != workspace || proposal.ConversationID != conversation.ID {
		return api.InboxItem{}, ErrForbidden
	}
	// 私有幂等键不会进入公开投影。
	var public map[string]json.RawMessage
	if json.Unmarshal(raw, &public) != nil {
		return api.InboxItem{}, ErrInvalid
	}
	delete(public, "_decisionKey")
	delete(public, "decisionKey")
	encoded, err := json.Marshal(public)
	item.Proposal = encoded
	if err != nil {
		return api.InboxItem{}, err
	}
	item.ID = "skybot-proposal:" + proposal.ID
	item.Summary = proposal.Summary
	item.CreatedAt = proposal.CreatedAt
	item.SourceStatus = proposal.Status
	item.SourceRef = api.InboxSourceRef{ResourceID: proposal.ID, ConversationID: conversation.ID, TurnID: proposal.TurnID}
	if proposal.Status != "pending" || !active {
		item.State = "resolved"
	}
	return item, nil
}

func (s *Store) inboxConversationState(workspace string, conversationRaw, turnRaw []byte) (api.Conversation, api.Turn, error) {
	var conversation api.Conversation
	var turn api.Turn
	if json.Unmarshal(conversationRaw, &conversation) != nil || json.Unmarshal(turnRaw, &turn) != nil {
		return conversation, turn, ErrInvalid
	}
	if conversation.UserID != s.owner || conversation.WorkspaceID != workspace || turn.UserID != s.owner || turn.WorkspaceID != workspace || turn.ConversationID != conversation.ID {
		return conversation, turn, ErrForbidden
	}
	return conversation, turn, nil
}
