package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type preparationHTTPStub struct {
	*chatFilesStub
	called  bool
	failure error
}

func (stub *preparationHTTPStub) GetConversationPreparation(_ context.Context, principal iam.Principal, ws, conv string) (workspaceagent.ConversationPreparation, error) {
	stub.called = true
	if principal.SubjectID != "user-1" || ws != "w" || conv != "c" {
		return workspaceagent.ConversationPreparation{}, workspaceagent.ErrForbidden
	}
	if stub.failure != nil {
		return workspaceagent.ConversationPreparation{}, stub.failure
	}
	return workspaceagent.ConversationPreparation{State: "ready", Resources: []workspaceagent.ConversationPreparationResource{
		{ID: "environment", Kind: "environment", Name: "environment", State: "ready"},
		{ID: "workspace", Kind: "workspace", Name: "workspace", State: "ready"},
	}}, nil
}

func TestConversationPreparationHTTPFailsClosed(t *testing.T) {
	for _, test := range []struct {
		name, query string
		failure     error
		status      int
		called      bool
	}{
		{"missing conversation", "workspaceId=w", nil, http.StatusBadRequest, false},
		{"foreign workspace", "workspaceId=other&conversationId=c", nil, http.StatusForbidden, false},
		{"foreign conversation", "workspaceId=w&conversationId=other", nil, http.StatusForbidden, true},
		{"environment conflict", "workspaceId=w&conversationId=c", workspaceagent.ErrExecutionEnvironment, http.StatusConflict, true},
		{"unavailable runtime", "workspaceId=w&conversationId=c", workspaceagent.ErrAgentServerUnavailable, http.StatusServiceUnavailable, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			stub := &preparationHTTPStub{chatFilesStub: &chatFilesStub{}, failure: test.failure}
			handler := New(Services{Chat: stub})
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/chat/conversation-preparation?"+test.query, nil))
			if recorder.Code != test.status || stub.called != test.called {
				t.Fatalf("status=%d called=%v body=%s", recorder.Code, stub.called, recorder.Body.String())
			}
		})
	}
}

func (stub *preparationHTTPStub) SubmitTurn(context.Context, iam.Principal, workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error) {
	return workspaceagent.Acceptance{}, workspaceagent.ErrConversationNotReady
}

func TestConversationPreparationHTTPAndSubmitConflict(t *testing.T) {
	stub := &preparationHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	request := authenticatedRequest(http.MethodGet, "/api/v1/chat/conversation-preparation?workspaceId=w&conversationId=c", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !stub.called {
		t.Fatalf("status=%d called=%v body=%s", recorder.Code, stub.called, recorder.Body.String())
	}
	request = authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","conversationId":"c","text":"work"}`))
	request.Header.Set("Idempotency-Key", "one")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("send status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertCode(t, recorder, "chat.preparation_not_ready")
}

func TestChatSendOmitsAgentBotIDWithoutTransportDefault(t *testing.T) {
	stub := &chatFilesStub{}
	handler := New(Services{Chat: stub})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","text":"work"}`))
	request.Header.Set("Idempotency-Key", "default-bot")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted || stub.submitRequest.AgentBotID != "" || stub.submitRequest.ConversationID != "" || stub.submitRequest.WorkspaceID != "w" {
		t.Fatalf("status=%d forwarded=%+v body=%s", recorder.Code, stub.submitRequest, recorder.Body.String())
	}
}
