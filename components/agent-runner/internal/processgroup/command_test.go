package processgroup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestConfigureCancellationPreservesOtherProcessAttributes(t *testing.T) {
	command := exec.CommandContext(t.Context(), "/bin/true")
	original := &syscall.SysProcAttr{Ctty: 12}
	command.SysProcAttr = original
	ConfigureCancellation(command)
	if !command.SysProcAttr.Setpgid || command.SysProcAttr.Ctty != 12 || original.Setpgid {
		t.Fatal("process group setup replaced or mutated caller attributes")
	}
	if command.WaitDelay != 2*time.Second || !errors.Is(command.Cancel(), os.ErrProcessDone) {
		t.Fatal("unstarted command has no bounded cancellation")
	}
}

func TestCancellationMapsMissingProcessGroupToProcessDone(t *testing.T) {
	command := exec.CommandContext(t.Context(), "/bin/true")
	ConfigureCancellation(command)
	process, err := os.FindProcess(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = process.Release() }()
	command.Process = process
	if err := command.Cancel(); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("missing process group cancellation: %v", err)
	}
}

func TestCancellationTerminatesInheritedOutputPipes(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	command := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 30 & printf ready; wait")
	ConfigureCancellation(command)
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make([]byte, 5)
	if _, err = stdout.Read(ready); err != nil || string(ready) != "ready" {
		t.Fatalf("child did not start: %q %v", ready, err)
	}
	cancel()
	started := time.Now()
	if err = command.Wait(); err == nil || time.Since(started) >= 2*time.Second {
		t.Fatalf("canceled process group retained pipes: %v", err)
	}
}
