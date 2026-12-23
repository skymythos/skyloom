package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/command"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	for k, v := range map[string]string{
		"LARKSUITE_CLI_DEFAULT_AS":         "user",
		"LARKSUITE_CLI_STRICT_MODE":        "user",
		"LARKSUITE_CLI_NO_UPDATE_NOTIFIER": "1",
		"LARKSUITE_CLI_NO_SKILLS_NOTIFIER": "1",
	} {
		_ = os.Setenv(k, v)
	}
	if err := command.NewCommand(os.Getenv).ExecuteContext(ctx); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
