// Package command 装配独立 Gateway；领域包不读取环境变量或退出进程。
package command

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/spf13/cobra"
)

type options struct {
	listen, baseURL, builtinURL, larkMCPURL, databaseURL, managementToken, encryptionKey, podIP string
	policy                                                                                      mcpendpoint.Policy
	getenv                                                                                      func(string) string
}

// NewCommand 仅在执行 serve 时连接数据库；help 和非法参数没有外部副作用。
func NewCommand(getenv func(string) string) *cobra.Command {
	o := options{listen: ":8093", baseURL: getenv("FUSION_MCP_GATEWAY_URL"), builtinURL: getenv("FUSION_MCP_BUILTIN_URL"), larkMCPURL: getenv("FUSION_MCP_LARK_URL"), databaseURL: getenv("FUSION_MCP_GATEWAY_DATABASE_URL"), managementToken: getenv("FUSION_MCP_GATEWAY_TOKEN"), encryptionKey: getenv("FUSION_MCP_GATEWAY_ENCRYPTION_KEY"), podIP: getenv("FUSION_POD_IP"), getenv: getenv}
	root := &cobra.Command{Use: "mcp-gateway", SilenceUsage: true, SilenceErrors: true}
	serve := &cobra.Command{Use: "serve", Short: "运行独立 MCP Gateway", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		policy, err := mcpendpoint.FromEnv(func(name string) (string, bool) { value := getenv(name); return value, value != "" })
		if err != nil {
			return err
		}
		o.policy = policy
		return run(cmd.Context(), o)
	}}
	serve.Flags().StringVar(&o.listen, "listen", o.listen, "HTTP 监听地址")
	serve.Flags().StringVar(&o.baseURL, "public-url", o.baseURL, "控制面及 Runner 可达的 Gateway 根地址")
	root.AddCommand(serve)
	return root
}

func run(ctx context.Context, o options) error {
	if strings.TrimSpace(o.builtinURL) == "" {
		return errors.New("configure FUSION_MCP_BUILTIN_URL for live enterprise MCP policy checks")
	}
	key, err := hex.DecodeString(o.encryptionKey)
	if err != nil || len(key) != 32 || len(o.managementToken) < 32 || o.databaseURL == "" || o.baseURL == "" {
		return errors.New("configure gateway URL, database URL, 32-byte hex encryption key and management token (at least 32 characters)")
	}
	defer clear(key)
	stopPprof, pprofErr := observability.StartPprofFromEnv(ctx)
	if pprofErr != nil {
		slog.Warn("start diagnostic pprof server", "error", pprofErr)
	}
	defer stopPprof()
	pool, err := openGatewayPool(ctx, o.databaseURL, o.getenv)
	if err != nil {
		return errors.New("invalid gateway database configuration")
	}
	defer pool.Close()
	store, err := storage.NewPostgres(ctx, pool, key)
	if err != nil {
		return err
	}
	service, err := gateway.New(gateway.Config{Store: store, BaseURL: o.baseURL, PeerBaseURL: resolvePeerBaseURL(o.podIP, o.listen), BuiltinURL: o.builtinURL, LarkMCPURL: o.larkMCPURL, ManagementToken: o.managementToken, SigningKey: key, Policy: o.policy})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", o.listen)
	if err != nil {
		return fmt.Errorf("listen gateway: %w", err)
	}
	server := &http.Server{Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second}
	return serveHTTP(ctx, server, listener)
}

func serveHTTP(ctx context.Context, server *http.Server, listener net.Listener) error {
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(drain); err != nil {
			_ = server.Close()
			return err
		}
		err := <-done
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func resolvePeerBaseURL(podIP, listenAddr string) string {
	ip := net.ParseIP(strings.TrimSpace(podIP))
	if ip == nil || ip.IsUnspecified() {
		return ""
	}
	_, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil || port == "" {
		port = "8093"
	}
	return "http://" + net.JoinHostPort(ip.String(), port)
}
