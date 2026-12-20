package taskruntime

import (
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCreateRejectsLocalMachineBeforeCallingTaskService(t *testing.T) {
	tasks := &fakeTasks{createdID: "unexpected-task"}
	handler := New(Services{Tasks: taskcontract.Application{Tasks: tasks}})
	request := authenticatedRequest(http.MethodPost, "/api/v1/task/create", []byte(`{"workspaceId":"w","executionTarget":{"kind":"local_machine","machineId":"old-machine"}}`))
	request.Header.Set("Idempotency-Key", "disabled-local")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusGone || tasks.created.WorkspaceID != "" {
		t.Fatalf("status=%d created=%#v body=%s", response.Code, tasks.created, response.Body.String())
	}
	assertCode(t, response, "native_machine_disabled")
}
