// agent-bridge is a deliberately stateless executable shim. Codex ACP and the
// official VS Code extension both require an executable speaking JSONL over
// stdio; the actual session, policy and process lifecycle stay in the Runner.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/bridge"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return bridge.Execute(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}
