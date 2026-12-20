// acp-stdio-shim wraps a native ACP CLI executable with a stateless bounded
// ring buffer so control-plane workers can reconnect over E2B envd without losing frames.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/acpshim"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	cmd := acpshim.NewCommand()
	cmd.SetArgs(os.Args[1:])
	cmd.SetIn(os.Stdin)
	cmd.SetOut(os.Stdout)
	cmd.SetErr(os.Stderr)
	if err := cmd.ExecuteContext(ctx); err != nil {
		return acpshim.ReportError(os.Stderr, err)
	}
	return 0
}
