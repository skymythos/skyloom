package gateway

import (
	"context"
	"net"
	"testing"

	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/grpcpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
)

type resolverService struct {
	sandboxaccessv1.UnimplementedSandboxAccessServiceServer
	t *testing.T
}

func (s resolverService) ResolveRoute(ctx context.Context, request *sandboxaccessv1.ResolveRouteRequest) (*sandboxaccessv1.ResolveRouteResponse, error) {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) != 1 || values[0] != "Bearer resolver-secret" || request.GetApp() != sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT || request.GetGrant().GetTaskId() != "task-1" {
		s.t.Fatalf("metadata=%v request=%#v", values, request)
	}
	return &sandboxaccessv1.ResolveRouteResponse{Upstream: "http://10.244.2.37:8082/", UpstreamBearer: "gateway-secret", RuntimeGeneration: 4}, nil
}

func (s resolverService) ResolveRunnerRoute(ctx context.Context, request *sandboxaccessv1.ResolveRunnerRouteRequest) (*sandboxaccessv1.ResolveRunnerRouteResponse, error) {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) != 1 || values[0] != "Bearer resolver-secret" || request.GetRouteId() != "sandbox-1" {
		s.t.Fatalf("metadata=%v request=%#v", values, request)
	}
	return &sandboxaccessv1.ResolveRunnerRouteResponse{Upstream: "http://10.244.2.37:8081", UpstreamBearer: "runner-secret", RuntimeGeneration: 4, UpstreamRouteId: "provider-route"}, nil
}

func TestGRPCResolverUsesNativeContractAndBearer(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	sandboxaccessv1.RegisterSandboxAccessServiceServer(server, resolverService{t: t})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	resolver, err := NewGRPCResolver("http://control-plane.test:8080", "resolver-secret", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resolver.Close() })
	grant := &sandboxaccessv1.SandboxAccessGrant{TaskId: "task-1", RuntimeGeneration: 4}
	route, err := resolver.Resolve(t.Context(), grant, sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT)
	if err != nil || route.Upstream.String() != "http://10.244.2.37:8082/" || route.UpstreamBearer != "gateway-secret" || route.RuntimeGeneration != 4 {
		t.Fatalf("route=%#v err=%v", route, err)
	}
	runnerRoute, err := resolver.ResolveRunner(t.Context(), "sandbox-1")
	if err != nil || runnerRoute.Upstream != "http://10.244.2.37:8081" || runnerRoute.Bearer != "runner-secret" || runnerRoute.UpstreamRouteID != "provider-route" || runnerRoute.RuntimeGeneration != 4 {
		t.Fatalf("runner route=%#v err=%v", runnerRoute, err)
	}
}

func TestGRPCResolverPoolsAndEvictsConnections(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	sandboxaccessv1.RegisterSandboxAccessServiceServer(server, resolverService{t: t})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	pool := grpcpool.New(grpcpool.Config{})
	t.Cleanup(func() { _ = pool.Close() })
	dialOpt := grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() })

	r1, err := NewGRPCResolverWithPool(pool, "http://control-plane.test:8080", "resolver-secret", dialOpt)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := NewGRPCResolverWithPool(pool, "http://control-plane.test:8080", "resolver-secret", dialOpt)
	if err != nil {
		t.Fatal(err)
	}
	if r1.connection != r2.connection || pool.Len() != 1 {
		t.Fatalf("expected pooled resolver connection reuse, len=%d", pool.Len())
	}
	_ = r1.Close()
	_ = r2.Close()
	r1.Evict("")
	if pool.Len() != 0 {
		t.Fatalf("expected Evict to remove resolver connection, len=%d", pool.Len())
	}
}

func BenchmarkGRPCResolverNewAndResolve(b *testing.B) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	sandboxaccessv1.RegisterSandboxAccessServiceServer(server, resolverService{})
	go func() { _ = server.Serve(listener) }()
	b.Cleanup(server.Stop)

	dialOpt := grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() })
	grant := &sandboxaccessv1.SandboxAccessGrant{TaskId: "task-1", RuntimeGeneration: 4}
	ctx := context.Background()

	b.Run("NewConnPerCall", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			resolver, err := NewGRPCResolver("http://control-plane.test:8080", "resolver-secret", dialOpt)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := resolver.Resolve(ctx, grant, sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT); err != nil {
				b.Fatal(err)
			}
			_ = resolver.Close()
		}
	})
	b.Run("PoolReuse", func(b *testing.B) {
		pool := grpcpool.New(grpcpool.Config{})
		b.Cleanup(func() { _ = pool.Close() })
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			resolver, err := NewGRPCResolverWithPool(pool, "http://control-plane.test:8080", "resolver-secret", dialOpt)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := resolver.Resolve(ctx, grant, sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT); err != nil {
				b.Fatal(err)
			}
			_ = resolver.Close()
		}
	})
}

func FuzzNormalizeFrameAncestors(f *testing.F) {
	f.Add("'self' https://console.fusion.example http://127.0.0.1:5173")
	f.Add("https://evil.example/path ftp://bad.example javascript:alert(1)")
	f.Fuzz(func(_ *testing.T, raw string) {
		normalized, err := normalizeFrameAncestors(raw)
		if err == nil && normalized == "" {
			panic("normalizeFrameAncestors returned empty allowlist without error")
		}
	})
}
