package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	workspaceagenteino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	agentbotremote "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/remote"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
)

func main() {
	address := flag.String("address", "127.0.0.1:8090", "gRPC listen address")
	maxConcurrent := flag.Int("max-concurrent", 32, "maximum concurrent Platform Assistant turns")
	allowInsecureListen := flag.Bool("allow-insecure-listen", false, "allow plaintext gRPC on a non-loopback address")
	tlsCertificate := flag.String("tls-certificate", "", "PEM TLS certificate path")
	tlsKey := flag.String("tls-key", "", "PEM TLS private key path")
	checkAddress := flag.String("check-address", "", "check a gRPC health endpoint and exit")
	checkTLSServerName := flag.String("check-tls-server-name", "", "TLS server name for health checks")
	checkCAFile := flag.String("check-ca-file", "", "CA bundle for TLS health checks")
	flag.Parse()
	if strings.TrimSpace(*checkAddress) != "" {
		if err := checkHealth(strings.TrimSpace(*checkAddress), strings.TrimSpace(*checkTLSServerName), strings.TrimSpace(*checkCAFile)); err != nil {
			slog.Error("Agent Bot health check failed", "error", err)
			os.Exit(1)
		}
		return
	}

	listener, err := net.Listen("tcp", strings.TrimSpace(*address))
	if err != nil {
		slog.Error("listen Agent Bot", "error", err)
		os.Exit(1)
	}
	defer listener.Close()
	serverOptions, err := transportOptions(listener.Addr(), *allowInsecureListen, strings.TrimSpace(*tlsCertificate), strings.TrimSpace(*tlsKey))
	if err != nil {
		slog.Error("configure Agent Bot transport", "error", err)
		os.Exit(2)
	}
	token, err := loadToken(strings.TrimSpace(os.Getenv("FUSION_AGENT_BOT_TOKEN_FILE")))
	if err != nil {
		slog.Error("configure Agent Bot authentication", "error", err)
		os.Exit(2)
	}
	authOptions, err := agentbotremote.ServerOptions(token)
	if err != nil {
		slog.Error("configure Agent Bot authentication", "error", err)
		os.Exit(2)
	}
	serverOptions = append(serverOptions, authOptions...)
	runtime, err := workspaceagenteino.New()
	if err != nil {
		slog.Error("open Agent Bot Eino runtime", "error", err)
		os.Exit(2)
	}
	implementation, err := agentbotremote.NewServer(runtime, *maxConcurrent)
	if err != nil {
		slog.Error("configure Agent Bot server", "error", err)
		os.Exit(2)
	}
	grpcServer := grpc.NewServer(serverOptions...)
	agentbotv1.RegisterAgentBotServiceServer(grpcServer, implementation)
	healthServer := health.NewServer()
	healthServer.SetServingStatus("", healthv1.HealthCheckResponse_SERVING)
	healthServer.SetServingStatus("fusion.agentbot.v1.AgentBotService", healthv1.HealthCheckResponse_SERVING)
	healthv1.RegisterHealthServer(grpcServer, healthServer)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serveResult := make(chan error, 1)
	go func() { serveResult <- grpcServer.Serve(listener) }()
	slog.Info("Agent Bot Server started", "address", listener.Addr().String(), "max_concurrent", *maxConcurrent)
	select {
	case serveErr := <-serveResult:
		if serveErr != nil && !errors.Is(serveErr, grpc.ErrServerStopped) {
			slog.Error("serve Agent Bot", "error", serveErr)
			os.Exit(1)
		}
	case <-ctx.Done():
		healthServer.SetServingStatus("", healthv1.HealthCheckResponse_NOT_SERVING)
		healthServer.SetServingStatus("fusion.agentbot.v1.AgentBotService", healthv1.HealthCheckResponse_NOT_SERVING)
		stopped := make(chan struct{})
		go func() { grpcServer.GracefulStop(); close(stopped) }()
		timer := time.NewTimer(15 * time.Second)
		defer timer.Stop()
		select {
		case <-stopped:
		case <-timer.C:
			grpcServer.Stop()
		}
	}
}

func transportOptions(address net.Addr, allowInsecure bool, certificatePath, keyPath string) ([]grpc.ServerOption, error) {
	if (certificatePath == "") != (keyPath == "") {
		return nil, errors.New("both TLS certificate and key are required")
	}
	if certificatePath != "" {
		transport, err := credentials.NewServerTLSFromFile(certificatePath, keyPath)
		if err != nil {
			return nil, errors.New("load Agent Bot TLS identity")
		}
		return []grpc.ServerOption{grpc.Creds(transport)}, nil
	}
	host, _, err := net.SplitHostPort(address.String())
	if err != nil || !allowInsecure && !loopback(host) {
		return nil, errors.New("plaintext Agent Bot must bind loopback unless explicitly allowed")
	}
	return nil, nil
}

func loadToken(path string) (string, error) {
	return agentbotremote.LoadTokenFile(path)
}

func checkHealth(address, tlsServerName, caFile string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	transport := credentials.TransportCredentials(insecure.NewCredentials())
	if tlsServerName != "" || caFile != "" {
		if tlsServerName == "" || caFile == "" {
			return errors.New("TLS health checks require both server name and CA file")
		}
		contents, err := os.ReadFile(caFile)
		if err != nil {
			return err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(contents) {
			return errors.New("health check CA bundle contains no certificates")
		}
		transport = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: tlsServerName, RootCAs: roots})
	}
	connection, err := grpc.NewClient("passthrough:///"+address, grpc.WithTransportCredentials(transport))
	if err != nil {
		return err
	}
	defer connection.Close()
	response, err := healthv1.NewHealthClient(connection).Check(ctx, &healthv1.HealthCheckRequest{Service: "fusion.agentbot.v1.AgentBotService"})
	if err != nil {
		return err
	}
	if response.GetStatus() != healthv1.HealthCheckResponse_SERVING {
		return fmt.Errorf("Agent Bot status is %s", response.GetStatus())
	}
	return nil
}

func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
