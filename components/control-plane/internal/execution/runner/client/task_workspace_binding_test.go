package runnerclient

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func workspaceBindingRequest() taskworkspace.Request {
	return taskworkspace.Request{Target: taskworkspace.Scope{WorkspaceID: "w", TaskID: "t", WorkNodeID: "build", Attempt: 1, ExecutionGeneration: 2, RuntimeGeneration: 3}, Area: "code", Operation: "list", Payload: json.RawMessage(`{}`)}
}

func TestTaskWorkspaceClientRejectsInvalidCallsBeforeRPC(t *testing.T) {
	server := &recordingRunnerV1{}
	client := newTestV1Client(t, server, "runner-secret")
	cases := map[string]func(*taskworkspace.Request, *string){
		"blank actor":       func(_ *taskworkspace.Request, actor *string) { *actor = " \t" },
		"missing scope":     func(r *taskworkspace.Request, _ *string) { r.Target.Attempt = 0 },
		"unknown operation": func(r *taskworkspace.Request, _ *string) { r.Operation = "shell" },
		"oversized payload": func(r *taskworkspace.Request, _ *string) {
			r.Payload = json.RawMessage(`{"content":"` + strings.Repeat("x", 12<<20) + `"}`)
		},
		"negative resolve": func(r *taskworkspace.Request, _ *string) { r.Operation = "resolve"; r.Target.Attempt = -1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			request, actor := workspaceBindingRequest(), "actor"
			mutate(&request, &actor)
			if _, err := client.TaskWorkspace(t.Context(), request, actor); !errors.Is(err, runnerport.ErrInvalidRequest) {
				t.Fatalf("invalid request error=%v", err)
			}
		})
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.taskWorkspaceRequest != nil {
		t.Fatal("invalid caller reached Runner")
	}
	var absent *V1Client
	if _, err := absent.TaskWorkspace(t.Context(), workspaceBindingRequest(), "actor"); !errors.Is(err, runnerport.ErrInvalidRequest) {
		t.Fatal(err)
	}
}

func TestTaskWorkspaceClientRejectsUnboundResponses(t *testing.T) {
	request := workspaceBindingRequest()
	base := taskworkspace.Response{Target: request.Target, Area: request.Area, Payload: json.RawMessage(`{}`)}
	cases := map[string]func(*taskworkspace.Response){
		"foreign workspace": func(r *taskworkspace.Response) { r.Target.WorkspaceID = "other" },
		"new attempt":       func(r *taskworkspace.Response) { r.Target.Attempt++ },
		"new execution":     func(r *taskworkspace.Response) { r.Target.ExecutionGeneration++ },
		"new runtime":       func(r *taskworkspace.Response) { r.Target.RuntimeGeneration++ },
		"new session":       func(r *taskworkspace.Response) { r.Target.SessionID = "new" },
		"foreign area":      func(r *taskworkspace.Response) { r.Area = "inputs" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			value := base
			mutate(&value)
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = decodeTaskWorkspaceResponse(&runnerv1.TaskWorkspaceResponse{DataJson: raw}, request); !errors.Is(err, runnerport.ErrProtocolViolation) {
				t.Fatalf("unbound response accepted: %v", err)
			}
		})
	}
	for _, raw := range []string{"", "{", `{} {}`, `{"unknown":true}`} {
		if _, err := decodeTaskWorkspaceResponse(&runnerv1.TaskWorkspaceResponse{DataJson: []byte(raw)}, request); !errors.Is(err, runnerport.ErrProtocolViolation) {
			t.Fatalf("malformed response %q error=%v", raw, err)
		}
	}
	if _, err := decodeTaskWorkspaceResponse(nil, request); !errors.Is(err, runnerport.ErrProtocolViolation) {
		t.Fatal(err)
	}
}

func TestTaskWorkspaceClientResolveAcceptsOnlyCurrentScopeForSameIdentity(t *testing.T) {
	request := workspaceBindingRequest()
	request.Operation = "resolve"
	request.Target.Attempt, request.Target.ExecutionGeneration, request.Target.RuntimeGeneration = 0, 0, 0
	result := taskworkspace.Response{Target: workspaceBindingRequest().Target, Area: "code", Payload: json.RawMessage(`{}`)}
	server := &recordingRunnerV1{}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	server.taskWorkspaceResponse = &runnerv1.TaskWorkspaceResponse{DataJson: raw}
	client := newTestV1Client(t, server, "runner-secret")
	if got, err := client.TaskWorkspace(t.Context(), request, "actor"); err != nil || got.Target != result.Target {
		t.Fatalf("resolve=%+v err=%v", got, err)
	}
	for _, mutate := range []func(*taskworkspace.Scope){
		func(s *taskworkspace.Scope) { s.TaskID = "other" },
		func(s *taskworkspace.Scope) { s.WorkNodeID = "other" },
		func(s *taskworkspace.Scope) { s.RuntimeGeneration = 0 },
	} {
		bad := result
		mutate(&bad.Target)
		if err := validateTaskWorkspaceResponse(bad, request); !errors.Is(err, runnerport.ErrProtocolViolation) {
			t.Fatal(err)
		}
	}
}

func TestTaskWorkspaceClientPreservesDomainFailureAndTransportFailure(t *testing.T) {
	for _, code := range []string{"invalid", "forbidden", "unavailable", "not_found", "stale_scope", "source_unproven", "writer_busy", "revision_conflict", "source_changed", "grant_busy", "grant_stale", "file_command_pending", "receipt_stale", "request_id_conflict"} {
		t.Run(code, func(t *testing.T) {
			server := &recordingRunnerV1{taskWorkspaceError: status.Error(codes.FailedPrecondition, "workspace:"+code)}
			client := newTestV1Client(t, server, "runner-secret")
			_, err := client.TaskWorkspace(t.Context(), workspaceBindingRequest(), "actor")
			var domain *runnerport.TaskWorkspaceError
			if !errors.As(err, &domain) || domain.Code != code || !strings.Contains(domain.Error(), code) {
				t.Fatal(err)
			}
		})
	}
	for _, remote := range []error{status.Error(codes.Unavailable, "disconnected"), status.Error(codes.Internal, "workspace:unknown_private_code")} {
		server := &recordingRunnerV1{taskWorkspaceError: remote}
		client := newTestV1Client(t, server, "runner-secret")
		_, err := client.TaskWorkspace(t.Context(), workspaceBindingRequest(), "actor")
		var domain *runnerport.TaskWorkspaceError
		if err == nil || errors.As(err, &domain) {
			t.Fatalf("transport failure lost: %v", err)
		}
	}
}
