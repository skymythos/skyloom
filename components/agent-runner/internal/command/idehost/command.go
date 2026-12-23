package idehost

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/ide"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/spf13/cobra"
)

type options struct {
	address, bindingRoot, runtimeRoot, worktreeRoot, extensionsDir string
	codeServer, agentBridge                                        string
	idleTTL                                                        time.Duration
}

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }
func (e *exitError) ExitCode() int { return e.code }

// NewCommand 创建 IDE Host 命令。--help 和参数校验不创建服务或监听端口。
func NewCommand() *cobra.Command {
	configuration := options{}
	command := &cobra.Command{
		Use: "ide-host", Short: "Run the Fusion IDE host",
		Args: func(command *cobra.Command, args []string) error {
			if err := cobra.NoArgs(command, args); err != nil {
				return &exitError{code: 2, err: err}
			}
			return nil
		},
		RunE:          func(command *cobra.Command, _ []string) error { return run(command.Context(), configuration) },
		SilenceErrors: true, SilenceUsage: true,
	}
	command.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return &exitError{code: 2, err: err} })
	flags := command.Flags()
	flags.StringVar(&configuration.address, "address", ":8082", "IDE Host HTTP listen address")
	flags.StringVar(&configuration.bindingRoot, "binding-root", "/var/run/fusion-agent", "Runner SessionGateway shared volume")
	flags.StringVar(&configuration.runtimeRoot, "runtime-root", "/var/lib/fusion-ide", "attempt-scoped code-server runtime directory")
	flags.StringVar(&configuration.worktreeRoot, "worktree-root", "/var/lib/fusion/worknodes", "allowed Runner attempt worktree root")
	flags.StringVar(&configuration.extensionsDir, "extensions-dir", "/opt/fusion/extensions", "shared immutable VS Code extension directory")
	flags.StringVar(&configuration.codeServer, "code-server", "code-server", "preinstalled code-server executable")
	flags.StringVar(&configuration.agentBridge, "agent-bridge", "/app/fusion-agent-bridge", "preinstalled stateless Agent stdio bridge")
	flags.DurationVar(&configuration.idleTTL, "idle-ttl", 30*time.Minute, "idle attempt process retention")
	return command
}

func run(ctx context.Context, configuration options) error {
	ideHost, err := ide.New(ide.Config{
		BindingRoot: configuration.bindingRoot, RuntimeRoot: configuration.runtimeRoot,
		WorktreeRoot: configuration.worktreeRoot, ExtensionsDir: configuration.extensionsDir,
		AgentBridge: configuration.agentBridge, InternalToken: os.Getenv("FUSION_IDE_INTERNAL_TOKEN"),
		IdleTTL: configuration.idleTTL, Launcher: ide.CodeServerLauncher{Command: configuration.codeServer},
	})
	if err != nil {
		return &exitError{code: 2, err: fmt.Errorf("configure agent IDE host: %w", err)}
	}
	defer func() { _ = ideHost.Close() }()

	server := &http.Server{Addr: configuration.address, Handler: ideHost, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go safego.Run("idehost.shutdown", func() {
		<-ctx.Done()
		shutdown, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
		_ = server.Shutdown(shutdown)
	})
	slog.Info("Fusion agent IDE host started", "address", configuration.address)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return &exitError{code: 1, err: fmt.Errorf("serve agent IDE host: %w", err)}
	}
	return nil
}
