package command

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/executor"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/server"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/skills"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/spf13/cobra"
)

type options struct {
	listen       string
	gatewayToken string
}

func NewCommand(getenv func(string) string) *cobra.Command {
	opts := options{
		listen:       ":8094",
		gatewayToken: getenv("FUSION_MCP_GATEWAY_TOKEN"),
	}
	root := &cobra.Command{Use: "lark-mcp", SilenceUsage: true, SilenceErrors: true}
	serve := &cobra.Command{
		Use:  "serve",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return run(c.Context(), opts)
		},
	}
	serve.Flags().StringVar(&opts.listen, "listen", opts.listen, "HTTP listen address")
	versionCmd := &cobra.Command{
		Use:  "version",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(c.OutOrStdout(), "lark-mcp v1.0.98")
			return err
		},
	}
	root.AddCommand(serve, versionCmd)
	return root
}

func run(ctx context.Context, opts options) (retErr error) {
	skillCatalog := skills.BuildCatalog()
	proxy, err := runtimeext.StartLoopbackProxy(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if closeErr := proxy.Close(drainCtx); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()
	if err := runtimeext.InitOnce(proxy, safehttp.New(30*time.Second), skillCatalog); err != nil {
		return err
	}
	registry, err := catalog.Compile()
	if err != nil {
		return err
	}
	exec := executor.New(registry, skillCatalog, proxy)
	srv, err := server.New(opts.gatewayToken, registry, skillCatalog, exec)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", opts.listen)
	if err != nil {
		return fmt.Errorf("listen lark-mcp: %w", err)
	}
	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	return serveHTTP(ctx, httpServer, ln)
}

func serveHTTP(ctx context.Context, srv *http.Server, ln net.Listener) error {
	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()
	group := safego.NewGroup(context.WithoutCancel(ctx), 1)
	done := make(chan error, 1)
	group.Go("lark-mcp-http", func(context.Context) error {
		err := srv.Serve(ln)
		done <- err
		return nil
	})
	select {
	case err := <-done:
		return err
	case <-serveCtx.Done():
		drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(drain); err != nil {
			return errors.Join(err, srv.Close())
		}
		err := <-done
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
