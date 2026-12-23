package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

type learningRetryStub struct {
	owner string
	calls int
	key   string
}

func (s *learningRetryStub) RetryTaskLearning(_ context.Context, workspaceID, taskID, userID, key string) error {
	s.calls++
	s.key = key
	if workspaceID != "w" || taskID != "task-a" || userID != s.owner {
		return taskcontract.ErrTaskNotFound
	}
	return nil
}

func TestTaskLearningRetryRequiresOwnerWorkspaceAndIdempotencyKey(t *testing.T) {
	stub := &learningRetryStub{owner: "user-2"}
	handler := New(Services{Tasks: taskcontract.Application{TaskLearningRetry: stub}})
	serve := func(workspaceID, key string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"workspaceId": workspaceID, "taskId": "task-a"})
		request := authenticatedRequest(http.MethodPost, "/api/v1/task/learning-retry", body)
		if key != "" {
			request.Header.Set("Idempotency-Key", key)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	if result := serve("w", "retry-a"); result.Code != http.StatusNotFound || stub.calls != 1 || stub.key != "retry-a" {
		t.Fatalf("other user retry = %d, calls=%d, key=%q, body=%s", result.Code, stub.calls, stub.key, result.Body.String())
	}
	if result := serve("other-workspace", "retry-a"); result.Code != http.StatusForbidden || stub.calls != 1 {
		t.Fatalf("other workspace retry = %d, calls=%d, body=%s", result.Code, stub.calls, result.Body.String())
	}
	if result := serve("w", ""); result.Code != http.StatusBadRequest || stub.calls != 1 {
		t.Fatalf("missing idempotency key = %d, calls=%d, body=%s", result.Code, stub.calls, result.Body.String())
	}
	stub.owner = "user-1"
	if result := serve("w", "retry-a"); result.Code != http.StatusAccepted || stub.calls != 2 {
		t.Fatalf("owner retry = %d, calls=%d, body=%s", result.Code, stub.calls, result.Body.String())
	}
}
