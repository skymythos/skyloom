package main

import (
	"errors"
	"log/slog"
	"os"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/idehost"
)

func main() {
	if err := idehost.NewCommand().Execute(); err != nil {
		slog.Error("run agent IDE host", "error", err)
		var coded interface{ ExitCode() int }
		if errors.As(err, &coded) {
			os.Exit(coded.ExitCode())
		}
		os.Exit(1)
	}
}
