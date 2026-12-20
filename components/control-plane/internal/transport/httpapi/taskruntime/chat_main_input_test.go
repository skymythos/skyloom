package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type mainInputHTTPStub struct {
	chatFilesStub
	input                        chat.SubmitTurnRequest
	err                          error
	stop                         chat.CancelTurnRequest
	getErr                       error
	inputCalls, stopCalls, reads int
	legacyCancels                int
}

func (s *mainInputHTTPStub) SubmitMainInput(_ context.Context, p iam.Principal, q chat.SubmitTurnRequest) (chat.Acceptance, error) {
	if p.SubjectID != "user-1" {
		return chat.Acceptance{}, chat.ErrForbidden
	}
	s.input = q
	s.inputCalls++
	return chat.Acceptance{Conversation: chat.Conversation{ID: q.ConversationID}}, s.err
}

func (s *mainInputHTTPStub) GetConversation(context.Context, iam.Principal, string, string) (chat.ConversationDetail, error) {
	s.reads++
	return chat.ConversationDetail{Conversation: chat.Conversation{ID: s.input.ConversationID}, Messages: []chat.Message{{ID: "input-message", Text: s.input.Text, MainInput: &api.MainInputReceipt{ID: "receipt", MessageID: "input-message", TurnID: "running-main", State: api.MainInputReceived}}}, Turns: []chat.Turn{{ID: "running-main", Status: chat.TurnRunning}}}, s.getErr
}

func (s *mainInputHTTPStub) CancelMainTurn(_ context.Context, _ iam.Principal, q chat.CancelTurnRequest) (chat.Turn, chat.Event, error) {
	s.stop, s.input.ConversationID = q, q.ConversationID
	s.stopCalls++
	return chat.Turn{ID: q.TurnID, MainInputStop: true}, chat.Event{}, s.err
}

func (s *mainInputHTTPStub) CancelTurn(context.Context, iam.Principal, chat.CancelTurnRequest) (chat.Turn, chat.Event, error) {
	s.legacyCancels++
	return chat.Turn{}, chat.Event{}, nil
}

func TestMainInputHTTPReturnsAuthoritativeReceiptSnapshot(t *testing.T) {
	stub := &mainInputHTTPStub{}
	h := New(Services{Chat: stub})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/main-input-send", []byte(`{"workspaceId":"w","conversationId":"main","text":"补充要求"}`))
	request.Header.Set("Idempotency-Key", "stable-input-key")
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	var envelope struct {
		Data chat.ConversationDetail `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusAccepted || stub.input.IdempotencyKey != "stable-input-key" || stub.input.UserThreadContinuation || stub.submitRequest.IdempotencyKey != "" || len(envelope.Data.Messages) != 1 || envelope.Data.Messages[0].MainInput.State != api.MainInputReceived || len(envelope.Data.Turns) != 1 {
		t.Fatalf("new input was routed as a second Turn or falsely delivered: status=%d input=%+v body=%s", response.Code, stub.input, response.Body.String())
	}
}

func TestMainInputHTTPKeepsPermissionAndFailureBoundaries(t *testing.T) {
	for _, scenario := range []struct {
		name, body string
		err        error
		key        bool
		status     int
	}{
		{"unsupported", `{"workspaceId":"w","conversationId":"main","text":"补充"}`, chat.ErrMainInputUnsupported, true, http.StatusConflict},
		{"changed-config", `{"workspaceId":"w","conversationId":"main","text":"补充"}`, chat.ErrMainInputConfiguration, true, http.StatusConflict},
		{"forbidden", `{"workspaceId":"w","conversationId":"main","text":"补充"}`, chat.ErrForbidden, true, http.StatusForbidden},
		{"foreign-workspace", `{"workspaceId":"other","conversationId":"main","text":"补充"}`, nil, true, http.StatusForbidden},
		{"missing-key", `{"workspaceId":"w","conversationId":"main","text":"补充"}`, nil, false, http.StatusBadRequest},
		{"forged-server-marker", `{"workspaceId":"w","conversationId":"main","text":"补充","mainInput":true}`, nil, true, http.StatusBadRequest},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			stub := &mainInputHTTPStub{err: scenario.err}
			request := authenticatedRequest(http.MethodPost, "/api/v1/chat/main-input-send", []byte(scenario.body))
			if scenario.key {
				request.Header.Set("Idempotency-Key", "stable-input-key")
			}
			response := httptest.NewRecorder()
			New(Services{Chat: stub}).ServeHTTP(response, request)
			if response.Code != scenario.status {
				t.Fatalf("status=%d want=%d body=%s", response.Code, scenario.status, response.Body.String())
			}
		})
	}
}

// 引用失效必须以稳定的错误码拒绝，不能被当成通用服务错误或成功接收。
func TestMainInputHTTPRejectsInvalidMessageReference(t *testing.T) {
	stub := &mainInputHTTPStub{err: chat.ErrMessageReferenceInvalid}
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/main-input-send", []byte(`{"workspaceId":"w","conversationId":"main","text":"补充","referencedMessageId":"missing"}`))
	request.Header.Set("Idempotency-Key", "invalid-reference")
	response := httptest.NewRecorder()
	New(Services{Chat: stub}).ServeHTTP(response, request)
	var envelope struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusBadRequest || envelope.Code != "chat.message_reference_invalid" || stub.reads != 0 {
		t.Fatalf("status=%d code=%q reads=%d", response.Code, envelope.Code, stub.reads)
	}
}

type reconcilingChatStub struct {
	mainInputHTTPStub
	reconcileCalls int
	reconcileErr   error
}

func (s *reconcilingChatStub) ReconcileCollaboration(context.Context, iam.Principal) error {
	s.reconcileCalls++
	return s.reconcileErr
}

func TestMainInputHTTPStopUsesDedicatedMainTurnOperation(t *testing.T) {
	stub := &mainInputHTTPStub{}
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/main-input-stop", []byte(`{"workspaceId":"w","conversationId":"main","turnId":"active-main","expectedRevision":2}`))
	response := httptest.NewRecorder()
	New(Services{Chat: stub}).ServeHTTP(response, request)
	if response.Code != http.StatusAccepted || stub.stop.TurnID != "active-main" || stub.stop.ExpectedRevision != 2 || stub.input.IdempotencyKey != "" {
		t.Fatalf("main stop reused send or lost target: status=%d stop=%+v body=%s", response.Code, stub.stop, response.Body.String())
	}
}

func TestGetConversationTriggersCollaborationReconciliationWhenSupported(t *testing.T) {
	stub := &reconcilingChatStub{}
	stub.input.ConversationID = "main"
	request := authenticatedRequest(http.MethodGet, "/api/v1/chat/conversation-get?workspaceId=w&conversationId=main", nil)
	response := httptest.NewRecorder()
	New(Services{Chat: stub}).ServeHTTP(response, request)
	if response.Code != http.StatusOK || stub.reconcileCalls != 1 || stub.reads != 1 {
		t.Fatalf("status=%d reconcileCalls=%d reads=%d body=%s", response.Code, stub.reconcileCalls, stub.reads, response.Body.String())
	}
}
