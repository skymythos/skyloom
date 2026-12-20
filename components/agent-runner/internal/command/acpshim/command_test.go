package acpshim_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/acpshim"
)

func TestCobraCommandHelpAndValidation(t *testing.T) {
	t.Parallel()

	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		cmd := acpshim.NewCommand()
		cmd.SetArgs(args)
		cmd.SetIn(strings.NewReader(""))
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			return acpshim.ReportError(&stderr, err), stdout.String(), stderr.String()
		}
		return 0, stdout.String(), stderr.String()
	}

	code, stdout, stderr := run("--help")
	if code != 0 {
		t.Fatalf("expected exit 0 on --help, got %d (stderr=%q)", code, stderr)
	}
	if !strings.Contains(stdout, "--runtime") || !strings.Contains(stdout, "--passthrough") {
		t.Fatalf("help output missing expected flags: %q", stdout)
	}

	// Missing required --runtime must exit non-zero without spawning anything.
	code, _, stderr = run()
	if code == 0 || !strings.Contains(stderr, "runtime") {
		t.Fatalf("expected non-zero exit when --runtime missing, got code=%d stderr=%q", code, stderr)
	}

	// Unknown runtime exits cleanly with code 1 and descriptive error.
	code, _, stderr = run("--runtime", "invalid-runtime")
	if code != 1 || !strings.Contains(stderr, "unknown agent runtime") {
		t.Fatalf("expected exit 1 on unknown runtime, got code=%d stderr=%q", code, stderr)
	}
	if acpshim.ReportError(&bytes.Buffer{}, nil) != 0 {
		t.Fatal("ReportError(nil) should return 0")
	}
}

func TestCobraCommandRunPropagatesExitCode(t *testing.T) {
	binDir := t.TempDir()
	codexStub := filepath.Join(binDir, "codex-acp")
	if err := os.WriteFile(codexStub, []byte("#!/bin/sh\necho ok\n"), 0o700); err != nil {
		t.Fatalf("write codex stub: %v", err)
	}
	claudeStub := filepath.Join(binDir, "claude-agent-acp")
	if err := os.WriteFile(claudeStub, []byte("#!/bin/sh\nexit 5\n"), 0o700); err != nil {
		t.Fatalf("write claude stub: %v", err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	cmd := acpshim.NewCommand()
	cmd.SetArgs([]string{"--runtime", "codex", "--passthrough"})
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if err := cmd.ExecuteContext(t.Context()); err != nil {
		t.Fatalf("expected exit 0 on codex stub, got %v", err)
	}
	if stdout.String() != "ok\n" {
		t.Fatalf("unexpected stdout: %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	failCmd := acpshim.NewCommand()
	failCmd.SetArgs([]string{"--runtime", "claude"})
	failCmd.SetIn(strings.NewReader(""))
	failCmd.SetOut(&stdout)
	failCmd.SetErr(&stderr)
	err := failCmd.ExecuteContext(t.Context())
	if code := acpshim.ReportError(&stderr, err); code != 5 {
		t.Fatalf("expected propagated exit code 5, got %d (err=%v)", code, err)
	}
}
