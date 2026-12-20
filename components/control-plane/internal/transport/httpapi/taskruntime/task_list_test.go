package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

type failingListTasks struct{ fakeTasks }

func (*failingListTasks) List(context.Context, taskcontract.ListQuery) (taskcontract.ListPage, error) {
	return taskcontract.ListPage{}, errors.New("database unavailable")
}

func TestTaskListReadFailureIsNotAnEmptySuccess(t *testing.T) {
	handler := New(Services{Tasks: taskcontract.Application{Tasks: &failingListTasks{}}})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, "/api/v1/task/list?workspaceId=w", nil))
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "task.list_failed") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestTaskListRejectsInvalidFilterAndOverflow(t *testing.T) {
	handler := New(Services{Tasks: taskcontract.Application{Tasks: &fakeTasks{}}})
	for _, query := range []string{"status=unknown", "page=9223372036854775807&size=100", "page=0", "size=101"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, "/api/v1/task/list?workspaceId=w&"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("query %s: status=%d body=%s", query, response.Code, response.Body.String())
		}
	}
}
