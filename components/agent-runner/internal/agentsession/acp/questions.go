package acpbot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	acp "github.com/coder/acp-go-sdk"
)

func (c *Client) HandleExtensionMethod(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if method != questionExtension || c.observer.Question == nil {
		return nil, acp.NewMethodNotFound(method)
	}
	request, callID, err := parseQuestion(raw)
	if err != nil {
		return nil, err
	}
	if c.sessionID == nil || request.SessionID != c.sessionID() {
		return nil, acp.NewInvalidParams(map[string]string{"reason": "invalid elicitation scope or form"})
	}
	result, err := c.observer.Question(ctx, port.Question{CallID: callID, ToolCallID: request.ToolCallID, Message: request.Message, Schema: request.Schema})
	if errors.Is(err, port.ErrQuestionUnavailable) {
		return nil, acp.NewInvalidParams(map[string]string{"reason": "question could not be created"})
	}
	if err != nil {
		return nil, err
	}
	return questionResponse(result), nil
}

type formQuestion struct {
	SessionID  string          `json:"sessionId"`
	RequestID  json.RawMessage `json:"requestId"`
	ToolCallID string          `json:"toolCallId"`
	Mode       string          `json:"mode"`
	Message    string          `json:"message"`
	Schema     json.RawMessage `json:"requestedSchema"`
}

func parseQuestion(raw json.RawMessage) (formQuestion, json.RawMessage, error) {
	var envelope struct {
		RPCID  json.RawMessage `json:"rpcId"`
		Params json.RawMessage `json:"params"`
	}
	var request formQuestion
	invalid := acp.NewInvalidParams(map[string]string{"reason": "invalid elicitation scope or form"})
	if json.Unmarshal(raw, &envelope) != nil || json.Unmarshal(envelope.Params, &request) != nil {
		return request, nil, invalid
	}
	if request.Mode != "form" || request.SessionID == "" || len(request.RequestID) > 0 {
		return request, nil, invalid
	}
	if len(envelope.RPCID) == 0 || bytes.Equal(envelope.RPCID, []byte("null")) {
		return request, nil, invalid
	}
	return request, envelope.RPCID, nil
}

func questionResponse(answer port.Answer) map[string]any {
	meta := map[string]string{"reason": answer.State}
	if answer.QuestionID != "" {
		meta["questionId"] = answer.QuestionID
	}
	result := map[string]any{"action": "cancel", "_meta": map[string]any{"fusion.io/user-question": meta}}
	switch answer.State {
	case uq.StateAnswered:
		result["action"] = "accept"
		result["content"] = answer.Content
	case uq.StateDeclined:
		result["action"] = "decline"
	}
	return result
}
