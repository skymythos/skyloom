package gateway

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"io"
	"net/url"
	"strings"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	runnersemantic "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const RunnerRouteMetadataKey = runnersemantic.RouteMetadataKey

var ErrRunnerRouteUnavailable = errors.New("Sandbox Runner route is unavailable")

type RunnerRoute struct {
	Upstream          string
	Bearer            string
	UpstreamRouteID   string
	RuntimeGeneration uint64
}

type RunnerRouteResolver interface {
	ResolveRunner(context.Context, string) (RunnerRoute, error)
}

// RunnerRelay is the only component allowed to turn a provider observation
// into a Runner connection. Its public surface is the generated Runner API;
// route lookup, credential replacement and transport details stay internal.
type RunnerRelay struct {
	runnerv1.UnimplementedRunnerServiceServer
	resolver RunnerRouteResolver
}

func NewRunnerRelay(resolver RunnerRouteResolver) (*RunnerRelay, error) {
	if resolver == nil {
		return nil, errors.New("Runner relay requires a route resolver")
	}
	return &RunnerRelay{resolver: resolver}, nil
}

func parseRunnerUpstream(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawPath != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" && parsed.Path != "/" {
		return "", ErrRunnerRouteUnavailable
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func (r *RunnerRelay) client(ctx context.Context) (context.Context, runnerv1.RunnerServiceClient, *grpc.ClientConn, error) {
	incoming, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return nil, nil, nil, status.Error(codes.Unauthenticated, "Runner relay authentication required")
	}
	routeIDs, authorizations := incoming.Get(RunnerRouteMetadataKey), incoming.Get("authorization")
	if len(routeIDs) != 1 || strings.TrimSpace(routeIDs[0]) == "" || len(routeIDs[0]) > 256 || strings.ContainsAny(routeIDs[0], "\r\n") || len(authorizations) != 1 {
		return nil, nil, nil, status.Error(codes.Unauthenticated, "Runner relay authentication required")
	}
	route, err := r.resolver.ResolveRunner(ctx, strings.TrimSpace(routeIDs[0]))
	if err != nil {
		return nil, nil, nil, status.Error(codes.Unavailable, "Sandbox Runner unavailable")
	}
	provided := strings.TrimSpace(strings.TrimPrefix(authorizations[0], "Bearer "))
	if provided == "" || len(provided) != len(route.Bearer) || subtle.ConstantTimeCompare([]byte(provided), []byte(route.Bearer)) != 1 {
		return nil, nil, nil, status.Error(codes.PermissionDenied, "Runner route credential rejected")
	}
	if len(route.UpstreamRouteID) > 256 || strings.ContainsAny(route.UpstreamRouteID, "\r\n") {
		return nil, nil, nil, status.Error(codes.Unavailable, "Sandbox Runner unavailable")
	}
	upstream, err := parseRunnerUpstream(route.Upstream)
	if err != nil || strings.TrimSpace(route.Bearer) == "" || route.RuntimeGeneration == 0 {
		return nil, nil, nil, status.Error(codes.Unavailable, "Sandbox Runner unavailable")
	}
	parsed, _ := url.Parse(upstream)
	var transport credentials.TransportCredentials
	if parsed.Scheme == "https" {
		transport = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: parsed.Hostname()})
	} else {
		transport = insecure.NewCredentials()
	}
	connection, err := grpc.NewClient("passthrough:///"+parsed.Host, grpc.WithTransportCredentials(transport))
	if err != nil {
		return nil, nil, nil, status.Error(codes.Unavailable, "Sandbox Runner unavailable")
	}
	upstreamMetadata := metadata.Pairs("authorization", "Bearer "+route.Bearer)
	if route.UpstreamRouteID != "" {
		upstreamMetadata.Append(RunnerRouteMetadataKey, route.UpstreamRouteID)
	}
	for _, key := range []string{"traceparent", "tracestate", "baggage"} {
		for _, value := range incoming.Get(key) {
			upstreamMetadata.Append(key, value)
		}
	}
	return metadata.NewOutgoingContext(ctx, upstreamMetadata), runnerv1.NewRunnerServiceClient(connection), connection, nil
}

func (r *RunnerRelay) Health(ctx context.Context, request *runnerv1.HealthRequest) (*runnerv1.HealthResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return client.Health(ctx, request)
}
func (r *RunnerRelay) StartExecution(ctx context.Context, request *runnerv1.StartExecutionRequest) (*runnerv1.StartExecutionResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return client.StartExecution(ctx, request)
}
func (r *RunnerRelay) GetExecution(ctx context.Context, request *runnerv1.GetExecutionRequest) (*runnerv1.GetExecutionResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return client.GetExecution(ctx, request)
}
func (r *RunnerRelay) ApplyCommand(ctx context.Context, request *runnerv1.ApplyCommandRequest) (*runnerv1.ApplyCommandResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return client.ApplyCommand(ctx, request)
}
func (r *RunnerRelay) ReadEventContent(ctx context.Context, request *runnerv1.ReadEventContentRequest) (*runnerv1.ReadEventContentResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return client.ReadEventContent(ctx, request)
}
func (r *RunnerRelay) ListStageFiles(ctx context.Context, request *runnerv1.ListStageFilesRequest) (*runnerv1.ListStageFilesResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return client.ListStageFiles(ctx, request)
}
func (r *RunnerRelay) ReadStageFile(ctx context.Context, request *runnerv1.ReadStageFileRequest) (*runnerv1.ReadStageFileResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return client.ReadStageFile(ctx, request)
}
func (r *RunnerRelay) ReadTaskDiff(ctx context.Context, request *runnerv1.ReadTaskDiffRequest) (*runnerv1.ReadTaskDiffResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	// 临时连接的关闭错误不覆盖上游业务结果。
	defer func() { _ = connection.Close() }()
	return client.ReadTaskDiff(ctx, request)
}
func (r *RunnerRelay) VerifyRuntimeRestore(ctx context.Context, request *runnerv1.VerifyRuntimeRestoreRequest) (*runnerv1.VerifyRuntimeRestoreResponse, error) {
	ctx, client, connection, err := r.client(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return client.VerifyRuntimeRestore(ctx, request)
}

func (r *RunnerRelay) WatchExecution(request *runnerv1.WatchExecutionRequest, downstream grpc.ServerStreamingServer[runnerv1.WatchExecutionResponse]) error {
	ctx, client, connection, err := r.client(downstream.Context())
	if err != nil {
		return err
	}
	defer connection.Close()
	upstream, err := client.WatchExecution(ctx, request)
	if err != nil {
		return err
	}
	for {
		response, recvErr := upstream.Recv()
		if errors.Is(recvErr, io.EOF) {
			return nil
		}
		if recvErr != nil {
			return recvErr
		}
		if err = downstream.Send(response); err != nil {
			return err
		}
	}
}

func (r *RunnerRelay) ExportRuntime(request *runnerv1.ExportRuntimeRequest, downstream grpc.ServerStreamingServer[runnerv1.ExportRuntimeResponse]) error {
	ctx, client, connection, err := r.client(downstream.Context())
	if err != nil {
		return err
	}
	defer connection.Close()
	upstream, err := client.ExportRuntime(ctx, request)
	if err != nil {
		return err
	}
	for {
		response, recvErr := upstream.Recv()
		if errors.Is(recvErr, io.EOF) {
			return nil
		}
		if recvErr != nil {
			return recvErr
		}
		if err = downstream.Send(response); err != nil {
			return err
		}
	}
}

func (r *RunnerRelay) ImportRuntime(downstream grpc.ClientStreamingServer[runnerv1.ImportRuntimeRequest, runnerv1.ImportRuntimeResponse]) error {
	ctx, client, connection, err := r.client(downstream.Context())
	if err != nil {
		return err
	}
	defer connection.Close()
	upstream, err := client.ImportRuntime(ctx)
	if err != nil {
		return err
	}
	for {
		request, recvErr := downstream.Recv()
		if errors.Is(recvErr, io.EOF) {
			response, closeErr := upstream.CloseAndRecv()
			if closeErr != nil {
				return closeErr
			}
			return downstream.SendAndClose(response)
		}
		if recvErr != nil {
			return recvErr
		}
		if err = upstream.Send(request); err != nil {
			return err
		}
	}
}
