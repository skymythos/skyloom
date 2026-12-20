package gateway

import (
	"context"
	"errors"
	"net"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type diffRunner struct {
	runnerv1.UnimplementedRunnerServiceServer
	request       *runnerv1.ReadTaskDiffRequest
	response      *runnerv1.ReadTaskDiffResponse
	authorization string
	routeID       string
	traceparent   string
	err           error
}

func (runner *diffRunner) ReadTaskDiff(ctx context.Context, request *runnerv1.ReadTaskDiffRequest) (*runnerv1.ReadTaskDiffResponse, error) {
	runner.request = proto.Clone(request).(*runnerv1.ReadTaskDiffRequest)
	runner.authorization = metadata.ValueFromIncomingContext(ctx, "authorization")[0]
	runner.routeID = metadata.ValueFromIncomingContext(ctx, RunnerRouteMetadataKey)[0]
	runner.traceparent = metadata.ValueFromIncomingContext(ctx, "traceparent")[0]
	return runner.response, runner.err
}

func newRunnerRelayFixture(t *testing.T, runner runnerv1.RunnerServiceServer) *RunnerRelay {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	runnerv1.RegisterRunnerServiceServer(server, runner)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	t.Cleanup(func() { _ = listener.Close() })
	relay, err := NewRunnerRelay(testRunnerResolver{route: RunnerRoute{Upstream: "http://" + listener.Addr().String(), Bearer: "runner-secret", UpstreamRouteID: "provider-route-7", RuntimeGeneration: 3}})
	if err != nil {
		t.Fatal(err)
	}
	return relay
}

func diffRelayContext(t *testing.T, bearer string) context.Context {
	t.Helper()
	return metadata.NewIncomingContext(t.Context(), metadata.Pairs(RunnerRouteMetadataKey, "sandbox-42", "authorization", "Bearer "+bearer, "traceparent", "00-228cbfe90a4d1ea593056c238bdb1c7f-0123456789abcdef-01"))
}

func TestRunnerRelayReadTaskDiffForwardsRangeAndResponse(t *testing.T) {
	want := &runnerv1.ReadTaskDiffResponse{BaseRevision: "base", Revision: "revision", Content: []byte("diff --git a/harvester.go b/harvester.go\n"), NextOffset: 157, Eof: true}
	runner := &diffRunner{response: want}
	relay := newRunnerRelayFixture(t, runner)
	request := &runnerv1.ReadTaskDiffRequest{WorkspaceId: "workspace", TaskId: "task", WorkNodeId: "fix-harvester-close", Offset: 123, Limit: 65536}
	got, err := relay.ReadTaskDiff(diffRelayContext(t, "runner-secret"), request)
	if err != nil {
		t.Fatalf("ReadTaskDiff: %v", err)
	}
	if !proto.Equal(got, want) || !proto.Equal(runner.request, request) {
		t.Fatalf("response=%v request=%v", got, runner.request)
	}
	if runner.authorization != "Bearer runner-secret" || runner.routeID != "provider-route-7" || runner.traceparent != "00-228cbfe90a4d1ea593056c238bdb1c7f-0123456789abcdef-01" {
		t.Fatal("upstream metadata was not forwarded")
	}
}

func TestRunnerRelayReadTaskDiffRejectsInvalidRouteCredential(t *testing.T) {
	runner := &diffRunner{}
	relay := newRunnerRelayFixture(t, runner)
	_, err := relay.ReadTaskDiff(diffRelayContext(t, "wrong"), &runnerv1.ReadTaskDiffRequest{})
	if status.Code(err) != codes.PermissionDenied || runner.request != nil {
		t.Fatalf("error=%v request=%v", err, runner.request)
	}
}

func TestRunnerRelayReadTaskDiffPreservesUpstreamError(t *testing.T) {
	runner := &diffRunner{err: status.Error(codes.FailedPrecondition, "stage diff unavailable")}
	relay := newRunnerRelayFixture(t, runner)
	_, err := relay.ReadTaskDiff(diffRelayContext(t, "runner-secret"), &runnerv1.ReadTaskDiffRequest{})
	if status.Code(err) != codes.FailedPrecondition || status.Convert(err).Message() != "stage diff unavailable" {
		t.Fatalf("ReadTaskDiff error=%v", err)
	}
}

func TestRunnerRelayReadTaskDiffRejectsUnavailableRoute(t *testing.T) {
	relay, err := NewRunnerRelay(unavailableDiffResolver{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = relay.ReadTaskDiff(diffRelayContext(t, "runner-secret"), &runnerv1.ReadTaskDiffRequest{})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("ReadTaskDiff error=%v", err)
	}
}

type unavailableDiffResolver struct{}

func (unavailableDiffResolver) ResolveRunner(context.Context, string) (RunnerRoute, error) {
	return RunnerRoute{}, errors.New("unavailable")
}
