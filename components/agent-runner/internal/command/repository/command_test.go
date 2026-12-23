package repository

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCommandHelpAndInvalidBudgetHaveNoFilesystemSideEffects(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"--timeout=0"}, {"--idle-timeout=2m"}, {"--unknown-flag"}, {"unexpected"}} {
		target := filepath.Join(t.TempDir(), "checkout")
		command := NewCommand()
		command.SetOut(&bytes.Buffer{})
		command.SetErr(&bytes.Buffer{})
		command.SetArgs(append(args, "--directory="+target))
		err := command.Execute()
		if args[0] != "--help" && err == nil {
			t.Fatalf("accepted %v", args)
		}
		if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
			t.Fatalf("command created directory: %v", statErr)
		}
	}
}

func TestCommandSIGTERMCancelsGitAndCleansDirectory(t *testing.T) {
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer server.Close()
	target := filepath.Join(t.TempDir(), "checkout")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRepositoryPrepareSignalHelper$")
	child.Env = append(os.Environ(), "FUSION_CLONE_SIGNAL_TEST_URL="+server.URL, "FUSION_CLONE_SIGNAL_TEST_TARGET="+target)
	var output bytes.Buffer
	child.Stdout = &output
	child.Stderr = &output
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- child.Wait() }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("child Git never connected")
	}
	if err := child.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("signal helper: %v %s", err, output.String())
		}
	case <-ctx.Done():
		t.Fatal("signal failed to stop clone")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("partial checkout survived SIGTERM: %v", err)
	}
}

func TestRepositoryPrepareSignalHelper(t *testing.T) {
	remote := os.Getenv("FUSION_CLONE_SIGNAL_TEST_URL")
	if remote == "" {
		return
	}
	command := NewCommand()
	command.SetArgs([]string{"--url=" + remote + "/repo.git", "--directory=" + os.Getenv("FUSION_CLONE_SIGNAL_TEST_TARGET"), "--branch=main"})
	if err := command.Execute(); !errors.Is(err, context.Canceled) {
		t.Fatalf("SIGTERM did not preserve cancellation: %v", err)
	}
}
