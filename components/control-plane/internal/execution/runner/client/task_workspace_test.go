package runnerclient

import (
	"errors"
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestTaskWorkspaceBufconnMapsRequestAndChecksResponseScope(t *testing.T) {
	server := &recordingRunnerV1{}
	client := newTestV1Client(t, server, "runner-secret")
	scope := taskworkspace.Scope{WorkspaceID: "workspace", TaskID: "task", WorkNodeID: "stage", Attempt: 2, ExecutionGeneration: 3, RuntimeGeneration: 4, SessionID: "session"}
	request := taskworkspace.Request{Target: scope, Area: "code", Operation: "edit", Payload: []byte(`{"requestId":"edit-1"}`)}
	response, err := client.TaskWorkspace(t.Context(), request, "trusted-user")
	if err != nil || response.Target != scope || response.Area != "code" || string(response.Payload) != string(request.Payload) {
		t.Fatalf("TaskWorkspace() = %+v, %v", response, err)
	}
	server.mu.Lock()
	gotRequest := server.taskWorkspaceRequest
	server.mu.Unlock()
	if gotRequest.GetTarget().GetWorkspaceId() != scope.WorkspaceID || gotRequest.GetTarget().GetTaskId() != scope.TaskID || gotRequest.GetTarget().GetWorkNodeId() != scope.WorkNodeID || gotRequest.GetTarget().GetAttempt() != 2 || gotRequest.GetTarget().GetExecutionGeneration() != 3 || gotRequest.GetTarget().GetRuntimeGeneration() != 4 || gotRequest.GetTarget().GetSessionId() != scope.SessionID || gotRequest.GetArea() != request.Area || gotRequest.GetOperation() != request.Operation || string(gotRequest.GetPayloadJson()) != string(request.Payload) || gotRequest.GetRequestedByUserId() != "trusted-user" {
		t.Fatalf("wire request = %+v", gotRequest)
	}

	server.mu.Lock()
	server.taskWorkspaceResponse = &runnerv1.TaskWorkspaceResponse{DataJson: []byte(`{"target":{"workspaceId":"workspace","taskId":"task","workNodeId":"other","attempt":2,"executionGeneration":3,"runtimeGeneration":4,"sessionId":"session"},"area":"code","payload":{}}`)}
	server.mu.Unlock()
	if _, err := client.TaskWorkspace(t.Context(), request, "trusted-user"); !errors.Is(err, runnerport.ErrProtocolViolation) {
		t.Fatalf("response with foreign target error = %v", err)
	}
}

func TestTaskWorkspaceMapsStableWorkspaceError(t *testing.T) {
	server := &recordingRunnerV1{taskWorkspaceError: status.Error(codes.FailedPrecondition, "workspace:revision_conflict")}
	client := newTestV1Client(t, server, "runner-secret")
	request := taskworkspace.Request{Target: taskworkspace.Scope{WorkspaceID: "workspace", TaskID: "task", WorkNodeID: "stage", Attempt: 1, ExecutionGeneration: 1, RuntimeGeneration: 1}, Area: "code", Operation: "list", Payload: []byte(`{}`)}
	_, err := client.TaskWorkspace(t.Context(), request, "trusted-user")
	var workspaceErr *runnerport.TaskWorkspaceError
	if !errors.As(err, &workspaceErr) || workspaceErr.Code != "revision_conflict" {
		t.Fatalf("TaskWorkspace error = %v", err)
	}
}
