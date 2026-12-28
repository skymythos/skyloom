package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func personalChatTurn(turn api.Turn) bool {
	var model struct {
		Source string `json:"source"`
	}
	return json.Unmarshal(turn.Model, &model) == nil && model.Source == api.PersonalChatSource
}

func (s *Server) acceptPersonalChat(ctx context.Context, q api.Request) (api.Acceptance, error) {
	if s.ctx.Err() != nil || q.Accept == nil || q.Native != nil || q.GroupContext != nil || q.Accept.Conversation.WorkspaceID != q.WorkspaceID {
		return api.Acceptance{}, ErrInvalid
	}
	in := *q.Accept
	if !privatePersonalChat(in) {
		return api.Acceptance{}, ErrInvalid
	}
	accepted, _, err := s.store.Accept(ctx, in, q.IdempotencyKey)
	return accepted, err
}

func privatePersonalChat(in api.Accept) bool {
	c := in.Conversation
	return personalChatTurn(in.Turn) && c.RuntimeID == "pi" && c.ThreadID == "" && c.ProjectRole != "discussion" &&
		in.CollaborationBatchID == "" && in.UserThreadContinuation == nil && in.ThreadSourceTurnID == "" &&
		in.ThreadWorkItemID == "" && in.ProjectDispatch == nil
}

func checkPersonalChatAdmission(ctx context.Context, tx *sql.Tx, c api.Conversation, personal bool) error {
	var active int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM turns WHERE conversation=?
		AND status IN ('queued','running') AND (? OR json_extract(document,'$.model.source')=?)`,
		c.ID, personal, api.PersonalChatSource).Scan(&active)
	if err != nil {
		return err
	}
	if active > 0 {
		return ErrActive
	}
	if !personal {
		return nil
	}
	if !personalChatConversation(c) {
		return ErrInvalid
	}
	q, err := readQueueState(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	if q.Paused || q.EditingTurnID != "" {
		return ErrActive
	}
	return nil
}

func personalChatConversation(c api.Conversation) bool {
	return c.RuntimeID == "pi" && c.ThreadID == "" && c.ProjectRole != "discussion" &&
		(c.AgentBotID == "" || c.AgentBotID == "assistant")
}

func (s *Server) completePersonalChat(ctx context.Context, q api.Request) (map[string]bool, error) {
	var result api.PersonalChatCompletion
	if !validTurnExecutionRequest(q) || json.Unmarshal(q.Value, &result) != nil || !validPersonalChatCompletion(result) {
		return nil, ErrInvalid
	}
	turn, err := s.personalChatExecution(ctx, q)
	if err != nil {
		return nil, err
	}
	if turn.Status != "running" {
		return map[string]bool{"applied": false}, s.store.exportLegacyJournalIfNeeded(ctx)
	}
	frame := native.Event{Kind: "completed", Text: result.Reply, Sequence: 1}
	if result.Failed {
		frame.Kind, frame.ErrorCode, frame.Text = "failed", "personal_subscription_failed", "个人 Runner 未完成本轮。请检查订阅连接后重试，或手动切回 MaaS。"
	}
	if err = s.store.AppendNative(ctx, q.WorkspaceID, q.ConversationID, q.TurnID, frame); err != nil {
		return nil, err
	}
	return map[string]bool{"applied": true}, s.store.exportLegacyJournalIfNeeded(ctx)
}

func (s *Server) personalChatExecution(ctx context.Context, q api.Request) (api.Turn, error) {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Turn{}, err
	}
	defer func() { _ = tx.Rollback() }()
	turn, err := s.store.turn(ctx, tx, q.WorkspaceID, q.ConversationID, q.TurnID)
	if err == nil && (!personalChatTurn(turn) || turn.UserID != s.store.owner) {
		return api.Turn{}, ErrForbidden
	}
	return turn, err
}

func validPersonalChatCompletion(result api.PersonalChatCompletion) bool {
	hasReply := strings.TrimSpace(result.Reply) != ""
	return hasReply != result.Failed && len(result.Reply) <= 256<<10
}
