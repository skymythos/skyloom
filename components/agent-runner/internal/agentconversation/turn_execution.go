package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func validTurnExecutionRequest(request api.Request) bool {
	return validID(request.WorkspaceID) && validID(request.ConversationID) && validID(request.TurnID)
}

func (s *Server) scopedExecutionTurn(ctx context.Context, tx *sql.Tx, request api.Request) (api.Conversation, api.Turn, error) {
	conversation, err := s.store.conversation(ctx, tx, request.WorkspaceID, request.ConversationID)
	if err != nil {
		return conversation, api.Turn{}, err
	}
	turn, err := s.store.turn(ctx, tx, request.WorkspaceID, request.ConversationID, request.TurnID)
	if err != nil {
		return conversation, turn, err
	}
	if !validScopedExecutionTurn(s.store.owner, conversation, turn, request) {
		return conversation, turn, ErrForbidden
	}
	return conversation, turn, nil
}

func validScopedExecutionTurn(owner string, conversation api.Conversation, turn api.Turn, request api.Request) bool {
	return conversation.ID == request.ConversationID && conversation.WorkspaceID == request.WorkspaceID && conversation.UserID == owner && turn.UserID == owner && turn.WorkspaceID == request.WorkspaceID && turn.ConversationID == request.ConversationID && turn.ID == request.TurnID
}

func (s *Server) turnExecution(ctx context.Context, request api.Request) (api.TurnExecution, error) {
	if !validTurnExecutionRequest(request) {
		return api.TurnExecution{}, ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.TurnExecution{}, err
	}
	defer func() { _ = tx.Rollback() }()
	conversation, turn, err := s.scopedExecutionTurn(ctx, tx, request)
	if err != nil {
		return api.TurnExecution{}, err
	}
	usage, err := readTurnExecutionUsage(ctx, tx, request.ConversationID, request.TurnID)
	if err != nil {
		return api.TurnExecution{}, err
	}
	value := api.TurnExecution{WorkItemID: turn.WorkItemID, ExecutionGeneration: turn.ExecutionGeneration, RequirementsRevision: turn.RequirementsRevision, UserID: turn.UserID, WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID, TurnID: turn.ID, ThreadID: conversation.ThreadID, ParentConversationID: conversation.ParentConversationID, ThreadSourceTurnID: turn.ThreadSourceTurnID, Status: turn.Status, Revision: turn.Revision, RuntimeGeneration: s.generation, StoppedAt: turn.StoppedAt, Usage: usage}
	return value, tx.Commit()
}

func readTurnExecutionUsage(ctx context.Context, tx *sql.Tx, conversation, turn string) ([]api.TurnUsage, error) {
	rows, err := tx.QueryContext(ctx, `SELECT json_extract(document,'$.data') FROM events WHERE conversation=? AND turn=? AND json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.kind') IN ('usage','completed','failed') ORDER BY cursor`, conversation, turn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	values := []api.TurnUsage{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var event native.Event
		if err = json.Unmarshal(raw, &event); err != nil {
			return nil, err
		}
		values = append(values, projectTurnExecutionUsage(event))
	}
	return values, rows.Err()
}

func projectTurnExecutionUsage(event native.Event) api.TurnUsage {
	return api.TurnUsage{Sequence: event.Sequence, Kind: event.Kind, Scope: event.UsageScope, InputTokens: event.InputTokens, OutputTokens: event.OutputTokens, ReasoningTokens: event.ReasoningTokens, CacheReadTokens: event.CacheReadTokens, CacheWriteTokens: event.CacheWriteTokens, ReportedCostUSD: event.ReportedCostUSD, ReasoningIncludedInOutput: event.ReasoningIncludedInOutput}
}

func (s *Server) getThreadMemberWait(ctx context.Context, request api.Request) (api.ThreadMemberWait, error) {
	if !validTurnExecutionRequest(request) {
		return api.ThreadMemberWait{}, ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.ThreadMemberWait{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, _, err = s.scopedExecutionTurn(ctx, tx, request); err != nil {
		return api.ThreadMemberWait{}, err
	}
	if err = tx.Commit(); err != nil {
		return api.ThreadMemberWait{}, err
	}
	return s.store.GetThreadMemberWait(ctx, request.WorkspaceID, request.ConversationID, request.TurnID)
}

func (s *Server) claimStep(request native.RunRequest, capacityAware, admit bool) func(context.Context, string, string, string) error {
	if request.ThreadPassResume != nil {
		expected := *request.ThreadPassResume
		return func(ctx context.Context, ws, conv, id string) error {
			return s.store.VerifyRunningThreadPassResume(ctx, ws, conv, id, expected)
		}
	}
	if capacityAware && !admit {
		return s.store.ReadyToStart
	}
	return s.store.Start
}

func (s *Server) queryConversationListPage(ctx context.Context, q api.Request) (any, error) {
	var query api.ConversationListQuery
	if json.Unmarshal(q.Value, &query) != nil {
		return nil, ErrInvalid
	}
	return s.store.ListPage(ctx, q.WorkspaceID, query)
}
