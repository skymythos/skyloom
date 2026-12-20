package gateway

import (
	"context"
	"crypto/tls"
	"errors"
	"net/url"
	"strings"

	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/grpcpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

var defaultResolverPool = grpcpool.New(grpcpool.Config{})

type GRPCResolver struct {
	pool       *grpcpool.Pool
	host       string
	release    func()
	connection *grpc.ClientConn
	client     sandboxaccessv1.SandboxAccessServiceClient
	token      string
}

func NewGRPCResolver(endpoint, token string, options ...grpc.DialOption) (*GRPCResolver, error) {
	var pool *grpcpool.Pool
	if len(options) == 0 {
		pool = defaultResolverPool
	}
	return NewGRPCResolverWithPool(pool, endpoint, token, options...)
}

// NewGRPCResolverWithPool constructs a GRPCResolver backed by an explicit gRPC connection pool.
func NewGRPCResolverWithPool(pool *grpcpool.Pool, endpoint, token string, options ...grpc.DialOption) (*GRPCResolver, error) {
	parsed, trimmedToken, err := parseResolverEndpoint(endpoint, token)
	if err != nil {
		return nil, err
	}
	transport := resolverTransport(parsed)
	dialOptions := append([]grpc.DialOption{grpc.WithTransportCredentials(transport)}, options...)
	target := "passthrough:///" + parsed.Host
	if pool != nil {
		connection, release, acquireErr := pool.Acquire(parsed.Scheme, parsed.Host, target, dialOptions...)
		if acquireErr != nil {
			return nil, acquireErr
		}
		return &GRPCResolver{
			pool:       pool,
			host:       parsed.Host,
			release:    release,
			connection: connection,
			client:     sandboxaccessv1.NewSandboxAccessServiceClient(connection),
			token:      trimmedToken,
		}, nil
	}
	connection, err := grpc.NewClient(target, dialOptions...)
	if err != nil {
		return nil, err
	}
	return &GRPCResolver{host: parsed.Host, connection: connection, client: sandboxaccessv1.NewSandboxAccessServiceClient(connection), token: trimmedToken}, nil
}

func parseResolverEndpoint(endpoint, token string) (*url.URL, string, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	trimmedToken := strings.TrimSpace(token)
	if err != nil || trimmedToken == "" || parsed.Host == "" || parsed.User != nil || !validResolverSchemePath(parsed) {
		return nil, "", errors.New("valid Control Plane Sandbox resolver origin and token are required")
	}
	return parsed, trimmedToken, nil
}

func validResolverSchemePath(parsed *url.URL) bool {
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	return parsed.RawQuery == "" && parsed.Fragment == "" && (parsed.Path == "" || parsed.Path == "/")
}

func resolverTransport(parsed *url.URL) credentials.TransportCredentials {
	if parsed.Scheme == "https" {
		return credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: parsed.Hostname()})
	}
	return insecure.NewCredentials()
}

func (r *GRPCResolver) Resolve(ctx context.Context, grant *sandboxaccessv1.SandboxAccessGrant, app sandboxaccessv1.SandboxApp) (Route, error) {
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+r.token)
	response, err := r.client.ResolveRoute(ctx, &sandboxaccessv1.ResolveRouteRequest{Grant: grant, App: app})
	if err != nil {
		r.evictIfUnhealthy(err)
		return Route{}, ErrRouteUnavailable
	}
	upstream, err := url.Parse(response.GetUpstream())
	if err != nil || !validUpstream(upstream) || strings.TrimSpace(response.GetUpstreamBearer()) == "" || response.GetRuntimeGeneration() == 0 {
		return Route{}, ErrRouteUnavailable
	}
	return Route{Upstream: upstream, UpstreamBearer: response.GetUpstreamBearer(), RuntimeGeneration: response.GetRuntimeGeneration()}, nil
}

func (r *GRPCResolver) ResolveRunner(ctx context.Context, routeID string) (RunnerRoute, error) {
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+r.token)
	response, err := r.client.ResolveRunnerRoute(ctx, &sandboxaccessv1.ResolveRunnerRouteRequest{RouteId: strings.TrimSpace(routeID)})
	if err != nil {
		r.evictIfUnhealthy(err)
		return RunnerRoute{}, ErrRunnerRouteUnavailable
	}
	upstream, err := parseRunnerUpstream(response.GetUpstream())
	if err != nil || strings.TrimSpace(response.GetUpstreamBearer()) == "" || response.GetRuntimeGeneration() == 0 {
		return RunnerRoute{}, ErrRunnerRouteUnavailable
	}
	return RunnerRoute{Upstream: upstream, Bearer: response.GetUpstreamBearer(), UpstreamRouteID: response.GetUpstreamRouteId(), RuntimeGeneration: response.GetRuntimeGeneration()}, nil
}

// Evict removes cached gRPC connections for host (or this resolver's host when empty).
func (r *GRPCResolver) Evict(host string) {
	if r == nil || r.pool == nil {
		return
	}
	if strings.TrimSpace(host) == "" {
		host = r.host
	}
	r.pool.Evict(host)
}

func (r *GRPCResolver) evictIfUnhealthy(err error) {
	if r == nil || r.pool == nil || err == nil {
		return
	}
	if status.Code(err) == codes.Unavailable {
		r.pool.Evict(r.host)
		return
	}
	if r.connection == nil {
		return
	}
	state := r.connection.GetState()
	if state == connectivity.TransientFailure || state == connectivity.Shutdown {
		r.pool.Evict(r.host)
	}
}

func (r *GRPCResolver) Close() error {
	if r == nil {
		return nil
	}
	if r.release != nil {
		r.release()
		return nil
	}
	if r.connection == nil {
		return nil
	}
	return r.connection.Close()
}
