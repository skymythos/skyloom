package main

import (
	"fmt"
	"os"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/harness"
)

func main() {
	if err := harness.Execute(os.Args[0], os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(harness.ExitCode(err))
	}
}
