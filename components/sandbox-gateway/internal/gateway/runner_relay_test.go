package gateway

import (
	"context"
	"net"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type testRunnerResolver struct {
	route RunnerRoute
}

func (resolver testRunnerResolver) ResolveRunner(context.Context, string) (RunnerRoute, error) {
	return resolver.route, nil
}

type healthRunner struct {
	runnerv1.UnimplementedRunnerServiceServer
	seenAuthorization string
	seenRouteID       string
}

func (runner *healthRunner) Health(ctx context.Context, _ *runnerv1.HealthRequest) (*runnerv1.HealthResponse, error) {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) == 1 {
		runner.seenAuthorization = values[0]
	}
	routes := metadata.ValueFromIncomingContext(ctx, RunnerRouteMetadataKey)
	if len(routes) == 1 {
		runner.seenRouteID = routes[0]
	}
	return &runnerv1.HealthResponse{Serving: true}, nil
}

func TestRunnerRelayResolvesOpaqueRouteAndReplacesUpstreamAuthorization(t *testing.T) {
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

	relay, err := NewRunnerRelay(testRunnerResolver{route: RunnerRoute{Upstream: "http://" + listener.Addr().String(), Bearer: "runner-secret", UpstreamRouteID: "provider-route-7", RuntimeGeneration: 3}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(RunnerRouteMetadataKey, "sandbox-42", "authorization", "Bearer runner-secret"))
	response, err := relay.Health(ctx, &runnerv1.HealthRequest{})
	if err != nil || !response.GetServing() || runner.seenAuthorization != "Bearer runner-secret" || runner.seenRouteID != "provider-route-7" {
		t.Fatalf("Health() = %#v, %v; upstream authorization=%q route=%q", response, err, runner.seenAuthorization, runner.seenRouteID)
	}

	bad := metadata.NewIncomingContext(t.Context(), metadata.Pairs(RunnerRouteMetadataKey, "sandbox-42", "authorization", "Bearer wrong"))
	if _, err = relay.Health(bad, &runnerv1.HealthRequest{}); err == nil {
		t.Fatal("Runner relay accepted a mismatched route bearer")
	}
}
