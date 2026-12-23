package main

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox-gateway/internal/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/sandbox-gateway/internal/imtransport"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	sandboxaccesssemantic "github.com/SkyMythos-ai/fusion-harness/contracts/sandboxaccess/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/spf13/cobra"
	"google.golang.org/grpc"
)

type options struct {
	address, runnerAddress, resolverEndpoint, frameAncestor, imAddress string
	insecureCookie                                                     bool
}

func newCommand() *cobra.Command {
	opts := options{}
	command := &cobra.Command{Use: "sandbox-gateway", Args: cobra.NoArgs, SilenceUsage: true, SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runGateway(ctx, opts)
		},
	}
	flags := command.Flags()
	flags.StringVar(&opts.address, "address", ":8083", "Sandbox Gateway listen address")
	flags.StringVar(&opts.runnerAddress, "runner-address", ":8084", "internal Runner gRPC relay listen address")
	flags.StringVar(&opts.resolverEndpoint, "control-plane-resolver", "http://fusion-control-plane.fusion.svc.cluster.local:8080", "authenticated Control Plane SandboxAccess gRPC origin")
	flags.BoolVar(&opts.insecureCookie, "insecure-cookie", false, "allow Sandbox access cookie over HTTP for local development")
	flags.StringVar(&opts.frameAncestor, "frame-ancestor", "'self'", "space-separated trusted Console origins allowed to embed Sandbox applications")
	flags.StringVar(&opts.imAddress, "im-address", os.Getenv("FUSION_IM_TRANSPORT_ADDRESS"), "internal authenticated IM gRPC listen address (empty disables IM)")
	return command
}

// legacyArgs 保留现有 Helm 使用的单横线长参数；只转换五个已知旧参数的拼写，
// 参数和值仍由同一个 Cobra 命令树解析，不建立第二套解析器。
func legacyArgs(args []string) []string {
	result := append([]string(nil), args...)
	for i, value := range result {
		if value == "--" {
			break
		}
		name, _, _ := strings.Cut(value, "=")
		switch name {
		case "-address", "-runner-address", "-control-plane-resolver", "-insecure-cookie", "-frame-ancestor":
			result[i] = "-" + value
		}
	}
	return result
}

func runGateway(ctx context.Context, opts options) error {
	token := strings.TrimSpace(os.Getenv("FUSION_IM_TRANSPORT_TOKEN"))
	if (opts.imAddress == "") != (token == "") {
		return errors.New("IM listen address and FUSION_IM_TRANSPORT_TOKEN must be configured together")
	}
	key, err := decodeKey(os.Getenv("FUSION_SANDBOX_ACCESS_KEY"))
	if err != nil {
		return err
	}
	sealer, err := sandboxaccesssemantic.NewSealer(key)
	if err != nil {
		return err
	}
	resolver, err := gateway.NewGRPCResolver(opts.resolverEndpoint, os.Getenv("FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN"))
	if err != nil {
		return err
	}
	defer func() { _ = resolver.Close() }()
	handler, err := gateway.New(gateway.Config{Sealer: sealer, Resolver: resolver, SecureCookie: !opts.insecureCookie, FrameAncestor: opts.frameAncestor})
	if err != nil {
		return err
	}
	relay, err := gateway.NewRunnerRelay(resolver)
	if err != nil {
		return err
	}
	runtime := &gatewayRuntime{http: &http.Server{Addr: opts.address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}}
	defer runtime.close(context.WithoutCancel(ctx))
	if err = runtime.addGRPC(opts.runnerAddress, func(server *grpc.Server) error { runnerv1.RegisterRunnerServiceServer(server, relay); return nil }); err != nil {
		return err
	}
	if opts.imAddress != "" {
		if err = runtime.addGRPC(opts.imAddress, func(server *grpc.Server) error { return imtransport.Register(server, token) }); err != nil {
			return err
		}
	}
	slog.Info("Fusion Sandbox Gateway started", "address", opts.address, "runner_address", opts.runnerAddress, "im_address", opts.imAddress)
	stopPprof, pprofErr := observability.StartPprofFromEnv(ctx)
	if pprofErr != nil {
		slog.Warn("start diagnostic pprof server", "error", pprofErr)
	}
	defer stopPprof()
	return runtime.serve(ctx)
}

type grpcListener struct {
	server   *grpc.Server
	listener net.Listener
}
type gatewayRuntime struct {
	http *http.Server
	grpc []grpcListener
}

func (r *gatewayRuntime) addGRPC(address string, register func(*grpc.Server) error) error {
	server := grpc.NewServer()
	if err := register(server); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	r.grpc = append(r.grpc, grpcListener{server, listener})
	return nil
}

func (r *gatewayRuntime) serve(ctx context.Context) error {
	failures := make(chan error, len(r.grpc)+1)
	for _, service := range r.grpc {
		go func() { failures <- service.server.Serve(service.listener) }()
	}
	go func() { failures <- r.http.ListenAndServe() }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-failures:
		if errors.Is(err, http.ErrServerClosed) || errors.Is(err, grpc.ErrServerStopped) {
			return nil
		}
		return err
	}
}

func (r *gatewayRuntime) close(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = r.http.Shutdown(ctx)
	for _, service := range r.grpc {
		timer := time.AfterFunc(5*time.Second, service.server.Stop)
		service.server.GracefulStop()
		timer.Stop()
		_ = service.listener.Close()
	}
}

func decodeKey(value string) ([]byte, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("FUSION_SANDBOX_ACCESS_KEY must be base64url encoded 32 bytes")
	}
	return decoded, nil
}
