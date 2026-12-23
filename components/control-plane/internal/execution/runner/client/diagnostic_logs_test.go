package runnerclient

import (
	"context"
	"errors"
	"strings"
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	runnercontract "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type diagnosticRunnerFixture struct {
	runnerv1.UnimplementedRunnerServiceServer
	response *runnerv1.ReadDiagnosticLogsResponse
	err      error
	request  *runnerv1.ReadDiagnosticLogsRequest
}

func (fixture *diagnosticRunnerFixture) ReadDiagnosticLogs(_ context.Context, request *runnerv1.ReadDiagnosticLogsRequest) (*runnerv1.ReadDiagnosticLogsResponse, error) {
	fixture.request = request
	return fixture.response, fixture.err
}

func TestV1ClientReadsBoundedDiagnosticLogsThroughAuthenticatedRPC(t *testing.T) {
	fixture := &diagnosticRunnerFixture{response: &runnerv1.ReadDiagnosticLogsResponse{TaskId: "task-a", WorkNodeId: "node-a", Attempt: 4, Generation: 2,
		Logs: []*runnerv1.DiagnosticLog{{Source: "claude_debug", Name: "session.txt", Scope: "worknode_runtime", Text: "missing executable", Truncated: true, ModifiedAt: "2026-10-09T00:00:00Z"}}}}
	client := newTestV1Client(t, fixture, "runner-secret")
	request := runnercontract.DiagnosticLogsRequest{WorkspaceID: "workspace-a", TaskID: "task-a", WorkNodeID: "node-a", Attempt: 4, Generation: 2, Source: "claude_debug", Limit: 4096}
	result, err := client.ReadDiagnosticLogs(t.Context(), request)
	if err != nil || result.Attempt != 4 || result.Generation != 2 || len(result.Logs) != 1 || result.Logs[0].Text != "missing executable" || !result.Logs[0].Truncated || fixture.request.GetWorkspaceId() != "workspace-a" {
		t.Fatalf("RPC diagnostic = %#v, %v", result, err)
	}
}

func TestV1ClientRejectsMalformedDiagnosticRepliesAndPreservesSafeErrors(t *testing.T) {
	request := runnercontract.DiagnosticLogsRequest{WorkspaceID: "workspace-a", TaskID: "task-a", WorkNodeID: "node-a", Source: "attempt_error", Limit: 16}
	for _, response := range []*runnerv1.ReadDiagnosticLogsResponse{
		{TaskId: "other", WorkNodeId: "node-a"},
		{TaskId: "task-a", WorkNodeId: "node-a", Logs: make([]*runnerv1.DiagnosticLog, 4)},
		{TaskId: "task-a", WorkNodeId: "node-a", Logs: []*runnerv1.DiagnosticLog{{Source: "attempt_error", Text: strings.Repeat("x", 17)}}},
		{TaskId: "task-a", WorkNodeId: "node-a", Logs: []*runnerv1.DiagnosticLog{{Source: "other"}}},
	} {
		client := newTestV1Client(t, &diagnosticRunnerFixture{response: response}, "runner-secret")
		if _, err := client.ReadDiagnosticLogs(t.Context(), request); !errors.Is(err, runnerport.ErrProtocolViolation) {
			t.Fatalf("malformed reply accepted: %#v, %v", response, err)
		}
	}
	client := newTestV1Client(t, &diagnosticRunnerFixture{err: status.Error(codes.Unavailable, "password=remote-secret")}, "runner-secret")
	if _, err := client.ReadDiagnosticLogs(t.Context(), request); err == nil || strings.Contains(err.Error(), "remote-secret") {
		t.Fatalf("remote secret/error = %v", err)
	}
	request.Source = "shell"
	if _, err := client.ReadDiagnosticLogs(t.Context(), request); !errors.Is(err, runnerport.ErrInvalidRequest) {
		t.Fatalf("invalid request = %v", err)
	}
	request.Source, request.Attempt = "attempt_error", 4
	if err := validateDiagnosticLogScope(request, &runnerv1.ReadDiagnosticLogsResponse{TaskId: "task-a", WorkNodeId: "node-a", Attempt: 3}); !errors.Is(err, runnerport.ErrProtocolViolation) {
		t.Fatalf("wrong attempt = %v", err)
	}
}
