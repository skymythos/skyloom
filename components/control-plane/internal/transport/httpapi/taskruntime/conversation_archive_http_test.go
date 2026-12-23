package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

type archiveHTTPStub struct{ calls int }

func (s *archiveHTTPStub) GetConversationArchive(_ context.Context, workspaceID, taskID string) (taskcontract.ConversationArchiveView, error) {
	s.calls++
	if workspaceID != "w" || taskID != "owned" {
		return taskcontract.ConversationArchiveView{}, taskcontract.ErrTaskNotFound
	}
	return taskcontract.ConversationArchiveView{Status: "ready", SnapshotID: "snapshot-1", Document: &taskcontract.ConversationArchive{Version: 1, TaskID: taskID, WorkspaceID: workspaceID, Messages: []taskcontract.ArchivedMessage{{ID: "m1", Role: "user", Text: "hello"}}}}, nil
}

func TestConversationArchiveHTTPAuthorizationAndMetadata(t *testing.T) {
	service := &archiveHTTPStub{}
	handler := New(Services{Tasks: taskcontract.Application{ConversationArchive: service}})
	cases := []struct {
		name, target  string
		authenticated bool
		status        int
		wantCall      bool
		wantDocument  bool
	}{
		{"full document", "/api/v1/task/conversation-archive?workspaceId=w&taskId=owned", true, http.StatusOK, true, true},
		{"metadata only", "/api/v1/task/conversation-archive?workspaceId=w&taskId=owned&metadataOnly=true", true, http.StatusOK, true, false},
		{"foreign workspace", "/api/v1/task/conversation-archive?workspaceId=other&taskId=owned", true, http.StatusForbidden, false, false},
		{"foreign task", "/api/v1/task/conversation-archive?workspaceId=w&taskId=foreign", true, http.StatusNotFound, true, false},
		{"anonymous", "/api/v1/task/conversation-archive?workspaceId=w&taskId=owned", false, http.StatusUnauthorized, false, false},
		{"invalid metadata only", "/api/v1/task/conversation-archive?workspaceId=w&taskId=owned&metadataOnly=1", true, http.StatusBadRequest, false, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var request *http.Request
			if test.authenticated {
				request = authenticatedRequest(http.MethodGet, test.target, nil)
			} else {
				request = httptest.NewRequest(http.MethodGet, test.target, nil)
			}
			calls := service.calls
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, test.status, recorder.Body.String())
			}
			if (service.calls > calls) != test.wantCall {
				t.Fatalf("service calls = %d, want call %v", service.calls-calls, test.wantCall)
			}
			if recorder.Code != http.StatusOK {
				return
			}
			var response struct {
				Data taskcontract.ConversationArchiveView `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Data.Status != "ready" || (response.Data.Document != nil) != test.wantDocument {
				t.Fatalf("response = %#v", response.Data)
			}
			if recorder.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control = %q", recorder.Header().Get("Cache-Control"))
			}
		})
	}
}
