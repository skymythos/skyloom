package gateway

import (
	"context"
	"net"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func (runner *healthRunner) ReadDiagnosticLogs(ctx context.Context, request *runnerv1.ReadDiagnosticLogsRequest) (*runnerv1.ReadDiagnosticLogsResponse, error) {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) == 1 {
		runner.seenAuthorization = values[0]
	}
	return &runnerv1.ReadDiagnosticLogsResponse{TaskId: request.GetTaskId(), WorkNodeId: request.GetWorkNodeId(), Attempt: request.GetAttempt(),
		Logs: []*runnerv1.DiagnosticLog{{Source: request.GetSource(), Scope: "attempt", Text: "missing executable"}}}, nil
}

func TestDiagnosticLogsRelayUsesScopedRouteAndKeepsEvidence(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	upstream := grpc.NewServer()
	runner := &healthRunner{}
	runnerv1.RegisterRunnerServiceServer(upstream, runner)
	go func() { _ = upstream.Serve(listener) }()
	t.Cleanup(upstream.Stop)
	relay, err := NewRunnerRelay(testRunnerResolver{route: RunnerRoute{Upstream: "http://" + listener.Addr().String(), Bearer: "runner-secret", RuntimeGeneration: 3}})
	if err != nil {
		t.Fatal(err)
	}
	request := &runnerv1.ReadDiagnosticLogsRequest{WorkspaceId: "workspace-a", TaskId: "task-a", WorkNodeId: "node-a", Attempt: 4, Source: "attempt_error", Limit: 4096}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(RunnerRouteMetadataKey, "sandbox-a", "authorization", "Bearer runner-secret"))
	result, err := relay.ReadDiagnosticLogs(ctx, request)
	if err != nil || result.GetTaskId() != "task-a" || result.GetAttempt() != 4 || result.GetLogs()[0].GetText() != "missing executable" || runner.seenAuthorization != "Bearer runner-secret" {
		t.Fatalf("relay evidence = %#v, %v", result, err)
	}
	if _, err := relay.ReadDiagnosticLogs(t.Context(), request); err == nil {
		t.Fatal("unbound route accepted")
	}
}
