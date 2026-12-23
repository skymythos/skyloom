package taskruntime

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func TestChatSendMarksAuthenticatedUserContinuation(t *testing.T) {
	stub := &chatFilesStub{}
	handler := New(Services{Chat: stub})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","conversationId":"thread","text":"继续处理"}`))
	request.Header.Set("Idempotency-Key", "continue-thread")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted || !stub.submitRequest.UserThreadContinuation || stub.submitRequest.ThreadSourceTurnID != "" {
		t.Fatalf("status=%d request=%#v body=%s", response.Code, stub.submitRequest, response.Body.String())
	}
	var untrusted chat.SubmitTurnRequest
	if err := json.Unmarshal([]byte(`{"userThreadContinuation":true,"threadSourceTurnId":"old-source"}`), &untrusted); err != nil {
		t.Fatal(err)
	}
	if untrusted.UserThreadContinuation || untrusted.ThreadSourceTurnID != "" {
		t.Fatalf("client supplied server identity: %#v", untrusted)
	}
}
