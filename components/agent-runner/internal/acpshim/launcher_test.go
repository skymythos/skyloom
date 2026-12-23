package acpshim_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/acpshim"
)

func TestCatalogStarterExecutesRealSubprocessAndExitCode(t *testing.T) {
	binDir := t.TempDir()
	workDir := t.TempDir()

	// Create stub executables matching agentruntime commands.
	writeStubExecutable(t, filepath.Join(binDir, "codex-acp"), "#!/bin/sh\nread line\nprintf 'codex:%s\\n' \"$line\"\n")
	writeStubExecutable(t, filepath.Join(binDir, "claude-agent-acp"), "#!/bin/sh\nexit 3\n")
	writeStubExecutable(t, filepath.Join(binDir, "fusion-pi-acp"), "#!/bin/sh\nexit 0\n")
	writeStubExecutable(t, filepath.Join(binDir, "dsh"), "#!/bin/sh\nexit 0\n")
	writeStubExecutable(t, filepath.Join(binDir, "qwen"), "#!/bin/sh\nexit 0\n")

	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code, err := acpshim.Run(t.Context(), acpshim.Config{
		RuntimeID:   "codex",
		WorkDir:     workDir,
		Passthrough: true,
	}, strings.NewReader("hello-acp\n"), &stdout, &stderr)
	if err != nil || code != 0 || stdout.String() != "codex:hello-acp\n" {
		t.Fatalf("codex real subprocess failed: code=%d err=%v out=%q", code, err, stdout.String())
	}

	stdout.Reset()
	code, err = acpshim.Run(t.Context(), acpshim.Config{
		RuntimeID: "claude",
	}, strings.NewReader(""), &stdout, &stderr)
	if err != nil || code != 3 {
		t.Fatalf("expected claude stub exit code 3 with nil err, got code=%d err=%v", code, err)
	}

	for _, rt := range []string{"pi", "deepseek", "qwen"} {
		stdout.Reset()
		code, err = acpshim.Run(t.Context(), acpshim.Config{
			RuntimeID: rt,
		}, strings.NewReader(""), &stdout, &stderr)
		if err != nil || code != 0 {
			t.Fatalf("%s stub failed: code=%d err=%v", rt, code, err)
		}
	}

	missingDir := filepath.Join(t.TempDir(), "nested", "run")
	stdout.Reset()
	code, err = acpshim.Run(t.Context(), acpshim.Config{
		RuntimeID:   "codex",
		WorkDir:     missingDir,
		Passthrough: true,
	}, strings.NewReader("created\n"), &stdout, &stderr)
	if err != nil || code != 0 || stdout.String() != "codex:created\n" {
		t.Fatalf("missing workdir auto-create failed: code=%d err=%v out=%q", code, err, stdout.String())
	}
	if st, statErr := os.Stat(missingDir); statErr != nil || !st.IsDir() {
		t.Fatalf("expected missing workdir %s to be created, err=%v", missingDir, statErr)
	}
}

func writeStubExecutable(t *testing.T, targetPath, script string) {
	t.Helper()
	if err := os.WriteFile(targetPath, []byte(script), 0o700); err != nil {
		t.Fatalf("write stub %s: %v", targetPath, err)
	}
}
