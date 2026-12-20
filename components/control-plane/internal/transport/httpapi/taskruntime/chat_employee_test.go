package taskruntime

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChatSendPreservesEmployeeAssignment(t *testing.T) {
	for _, conversationID := range []string{"", "existing"} {
		t.Run(conversationID, func(t *testing.T) {
			stub := &chatFilesStub{}
			request := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","conversationId":"`+conversationID+`","text":"协作验收","employeeId":"employee-a","projectId":"project-a","conversationType":"agent_session"}`))
			request.Header.Set("Idempotency-Key", "employee-send")
			response := httptest.NewRecorder()
			New(Services{Chat: stub}).ServeHTTP(response, request)
			input := stub.submitRequest
			if response.Code != http.StatusAccepted || input.EmployeeID != "employee-a" || input.ConversationID != conversationID || input.ProjectID != "project-a" || input.IdempotencyKey != "employee-send" {
				t.Fatalf("employee assignment lost: status=%d input=%+v body=%s", response.Code, input, response.Body.String())
			}
		})
	}
}

func TestChatEmployeeSendKeepsRequestBoundaries(t *testing.T) {
	for _, scenario := range []struct {
		name, body string
		status     int
	}{
		{"foreign-workspace", `{"workspaceId":"other","text":"协作","employeeId":"employee-a"}`, http.StatusForbidden},
		{"unknown-field", `{"workspaceId":"w","text":"协作","employeeId":"employee-a","employeeOwnerId":"forged"}`, http.StatusBadRequest},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			stub := &chatFilesStub{}
			request := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(scenario.body))
			request.Header.Set("Idempotency-Key", "employee-rejected")
			response := httptest.NewRecorder()
			New(Services{Chat: stub}).ServeHTTP(response, request)
			if response.Code != scenario.status || stub.submitRequest.IdempotencyKey != "" {
				t.Fatalf("rejected request reached submission: status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}
