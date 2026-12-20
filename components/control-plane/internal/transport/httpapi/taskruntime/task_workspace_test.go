package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

type taskWorkspaceServiceStub struct {
	request   taskworkspace.Request
	principal identity.Principal
	result    taskworkspace.Response
	err       error
	calls     int
}

func (s *taskWorkspaceServiceStub) TaskWorkspace(_ context.Context, principal identity.Principal, request taskworkspace.Request) (taskworkspace.Response, error) {
	s.calls++
	s.principal, s.request = principal, request
	return s.result, s.err
}

func TestTaskWorkspaceHTTPForwardsBoundRequestAndRejectsSpoofedFields(t *testing.T) {
	service := &taskWorkspaceServiceStub{result: taskworkspace.Response{Target: taskworkspace.Scope{WorkspaceID: "w", TaskID: "t", WorkNodeID: "code", Attempt: 3, ExecutionGeneration: 5, RuntimeGeneration: 2}, Area: "inputs", Payload: json.RawMessage(`{"entries":[]}`)}}
	handler := New(Services{Tasks: taskcontract.Application{Workspace: service}})
	body := `{"target":{"workspaceId":"w","taskId":"t","workNodeId":"code","attempt":3,"executionGeneration":5,"runtimeGeneration":2,"sessionId":""},"area":"inputs","operation":"list","payload":{"path":"."}}`
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, authenticatedRequest(http.MethodPost, "/api/v1/task/workspace", []byte(body)))
	if out.Code != http.StatusOK || service.calls != 1 || service.principal.SubjectID != "user-1" || service.request.Target.Attempt != 3 || service.request.Payload == nil {
		t.Fatalf("bound request was not forwarded: code=%d calls=%d principal=%+v request=%+v body=%s", out.Code, service.calls, service.principal, service.request, out.Body.String())
	}
	for _, invalid := range []string{`{"target":{"workspaceId":"w","taskId":"t","workNodeId":"code","attempt":3,"executionGeneration":5,"runtimeGeneration":2,"sessionId":""},"area":"inputs","operation":"list","payload":{},"actor":"attacker"}`, `{"target":{"workspaceId":"w","taskId":"t","workNodeId":"code","attempt":0,"executionGeneration":5,"runtimeGeneration":2,"sessionId":""},"area":"inputs","operation":"list","payload":{}}`} {
		out = httptest.NewRecorder()
		handler.ServeHTTP(out, authenticatedRequest(http.MethodPost, "/api/v1/task/workspace", []byte(invalid)))
		if out.Code != http.StatusBadRequest || service.calls != 1 {
			t.Fatalf("invalid request reached service: code=%d calls=%d body=%s", out.Code, service.calls, out.Body.String())
		}
	}
}

func TestTaskWorkspaceHTTPMapsTypedErrorsAndMissingService(t *testing.T) {
	service := &taskWorkspaceServiceStub{}
	handler := New(Services{Tasks: taskcontract.Application{Workspace: service}})
	body := `{"target":{"workspaceId":"w","taskId":"t","workNodeId":"code","attempt":3,"executionGeneration":5,"runtimeGeneration":2,"sessionId":""},"area":"inputs","operation":"list","payload":{}}`
	for _, tc := range []struct {
		code string
		want int
	}{{"stale_scope", http.StatusConflict}, {"forbidden", http.StatusForbidden}, {"not_found", http.StatusNotFound}, {"unavailable", http.StatusServiceUnavailable}} {
		service.err = &runnerport.TaskWorkspaceError{Code: tc.code}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, authenticatedRequest(http.MethodPost, "/api/v1/task/workspace", []byte(body)))
		if out.Code != tc.want {
			t.Fatalf("%s mapped to %d, want %d: %s", tc.code, out.Code, tc.want, out.Body.String())
		}
	}
	out := httptest.NewRecorder()
	New(Services{}).ServeHTTP(out, authenticatedRequest(http.MethodPost, "/api/v1/task/workspace", []byte(body)))
	if out.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing service mapped to %d", out.Code)
	}
	for _, unavailableErr := range []error{
		taskcontract.ErrSessionContinuationUnavailable,
		runnerport.ErrSessionContinuationUnavailable,
		taskpolicy.ErrUnavailable,
		executioncore.ErrTargetUnavailable,
	} {
		service.err = unavailableErr
		out = httptest.NewRecorder()
		handler.ServeHTTP(out, authenticatedRequest(http.MethodPost, "/api/v1/task/workspace", []byte(body)))
		if out.Code != http.StatusServiceUnavailable {
			t.Fatalf("%v mapped to %d, want 503: %s", unavailableErr, out.Code, out.Body.String())
		}
	}
	_ = errors.Is(nil, nil)
}
