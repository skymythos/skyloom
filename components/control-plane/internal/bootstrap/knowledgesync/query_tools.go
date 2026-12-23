package knowledgesync

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

type sessionKnowledgeRecall interface {
	RecallSession(context.Context, knowledge.Principal, knowledge.SessionRecallRequest) (knowledge.SessionRecallResult, error)
}

type knowledgeRecallInput struct {
	Query           string `json:"query"`
	KnowledgeBaseID string `json:"knowledgeBaseId,omitempty"`
	Limit           int    `json:"limit,omitempty"`
}

func RecallRegistration(service RecallSearcher) workspaceagent.QueryToolRegistration {
	return workspaceagent.QueryToolRegistration{Definition: workspaceagent.QueryToolDefinition{
		Name: "knowledge_recall", Version: "v1",
		Description:  "Search authorized published Knowledge for the current user and Workspace. A retrieval-test Turn is pinned to its Knowledge Base by the platform. A successful durable Conversation query returns evidenceId for usage reporting. status=error is a failed retrieval, never an empty successful result.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["query"],"properties":{"query":{"type":"string","minLength":1,"maxLength":2000},"knowledgeBaseId":{"type":"string","minLength":1,"maxLength":200},"limit":{"type":"integer","minimum":1,"maximum":8}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["status"],"properties":{"status":{"enum":["ok","error"]},"hits":{"type":"array"},"count":{"type":"integer","minimum":0},"evidenceId":{"type":"string"},"code":{"type":"string"}},"additionalProperties":false}`),
		Timeout:      30 * time.Second, MaxOutputBytes: 64 << 10,
	}, Executor: NewRecallQueryExecutor(service)}
}

func executeSessionRecall(ctx context.Context, service RecallSearcher, actor knowledge.Principal, call workspaceagent.QueryToolCall, input knowledgeRecallInput) (json.RawMessage, error) {
	recaller, ok := service.(sessionKnowledgeRecall)
	if !ok {
		return nil, workspaceagent.ErrQueryToolUnavailable
	}
	result, err := recaller.RecallSession(ctx, actor, knowledge.SessionRecallRequest{
		WorkspaceID: call.WorkspaceID, ConversationID: call.ConversationID, TurnID: call.TurnID,
		KnowledgeBaseID: input.KnowledgeBaseID, Query: input.Query, Limit: input.Limit, ExecutionKind: call.ExecutionKind,
	})
	if err != nil {
		return knowledgeRecallFailure(err)
	}
	return json.Marshal(map[string]any{"status": "ok", "hits": result.Hits, "count": result.Count, "evidenceId": result.EvidenceID})
}

func knowledgeRecallFailure(err error) (json.RawMessage, error) {
	code := ""
	for _, candidate := range []struct {
		err  error
		code string
	}{
		{knowledge.ErrForbidden, "knowledge.forbidden"}, {knowledge.ErrNotFound, "knowledge.not_found"},
		{knowledge.ErrReleasePending, "knowledge.release_pending"}, {knowledge.ErrRuntimeNotConfigured, "knowledge.runtime_not_configured"},
		{knowledge.ErrBackendUnavailable, "knowledge.backend_unavailable"}, {knowledge.ErrInvalid, "request.invalid"},
	} {
		if errors.Is(err, candidate.err) {
			code = candidate.code
			break
		}
	}
	if code == "" || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	return json.Marshal(map[string]any{"status": "error", "code": code})
}

func decodeKnowledgeRecall(call workspaceagent.QueryToolCall) (knowledgeRecallInput, error) {
	var input knowledgeRecallInput
	if json.Unmarshal(call.Arguments, &input) != nil || strings.TrimSpace(input.Query) == "" {
		return input, workspaceagent.ErrInvalidQueryTool
	}
	input.Query = strings.TrimSpace(input.Query)
	if input.Limit == 0 {
		input.Limit = 5
	}
	if input.Limit < 1 || input.Limit > 8 {
		return input, workspaceagent.ErrInvalidQueryTool
	}
	if call.KnowledgeBaseID != "" {
		if input.KnowledgeBaseID != "" && input.KnowledgeBaseID != call.KnowledgeBaseID {
			return input, workspaceagent.ErrQueryToolAuthorization
		}
		input.KnowledgeBaseID = call.KnowledgeBaseID
	}
	return input, nil
}
