package main

import (
	"log/slog"
	"os"
)

func main() {
	command := newCommand()
	command.SetArgs(legacyArgs(os.Args[1:]))
	if err := command.Execute(); err != nil {
		slog.Error("serve Sandbox Gateway", "error", err)
		os.Exit(1)
	}
}
