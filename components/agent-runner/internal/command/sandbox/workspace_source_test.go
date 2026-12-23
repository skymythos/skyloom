package sandbox

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
)

func TestWorkspaceSourceInitHelpAndArgumentValidationDoNotRunInit(t *testing.T) {
	command := newWorkspaceSourceInitCommand()
	var output bytes.Buffer
	command.SetOut(&output)
	command.SetErr(&output)
	command.SetArgs([]string{"--help"})
	if err := command.Execute(); err != nil {
		t.Fatalf("help failed: %v", err)
	}
	if !bytes.Contains(output.Bytes(), []byte("workspace-source-init")) {
		t.Fatalf("help output=%s", output.String())
	}

	run := false
	command = newWorkspaceSourceInitCommand()
	command.RunE = func(_ *cobra.Command, _ []string) error { run = true; return nil }
	command.SetArgs([]string{"unexpected-argument"})
	if err := command.Execute(); err == nil {
		t.Fatal("unexpected arguments were accepted")
	}
	if run {
		t.Fatal("init handler ran before fixed-path argument validation")
	}
}
