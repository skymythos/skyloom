package terminalbroker

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestBrokerCloseStopsDirectPTYProcessGroup(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "child")
	broker, err := New(Config{Context: t.Context(), Resolve: func(context.Context, *http.Request) (Target, error) { return Target{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = broker.Close() })
	session, err := broker.acquire(Target{ID: "terminal", UserID: "owner", Command: Command{Path: "/bin/sh", Args: []string{"-c", `trap '' HUP; sleep 300 & echo $! > "$1"; wait`, "terminal", marker}}}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	child := waitPTYChild(t, marker)
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	stopped := make(chan error, 1)
	go func() { stopped <- broker.Close() }()
	select {
	case err = <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("broker close blocked")
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		status, statErr := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(child)).Output()
		if statErr != nil || strings.HasPrefix(strings.TrimSpace(string(status)), "Z") {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("PTY child %d survived session %d close", child, session.command.Process.Pid)
		case <-ticker.C:
		}
	}
}

func waitPTYChild(t *testing.T, marker string) int {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		if raw, err := os.ReadFile(marker); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				return pid
			}
		}
		select {
		case <-deadline.C:
			t.Fatal("PTY child did not start")
			return 0
		case <-ticker.C:
		}
	}
}

// shell 正常结束后，开发者显式启动的后台服务仍归开发机使用；清理旧回放不应再杀该进程组。
func TestBrokerClosePreservesServicesAfterPTYProcessExited(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child")
	broker, err := New(Config{Context: t.Context(), Resolve: func(context.Context, *http.Request) (Target, error) { return Target{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = broker.Close() })
	value, err := broker.acquire(Target{ID: "terminal", UserID: "owner", Command: Command{Path: "/bin/sh", Args: []string{"-c", `trap '' HUP; sleep 300 & echo $! > "$1"; exit`, "terminal", marker}}}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	child := waitPTYChild(t, marker)
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	select {
	case <-value.done:
	case <-time.After(3 * time.Second):
		t.Fatal("shell did not exit")
	}
	if err = broker.Close(); err != nil {
		t.Fatal(err)
	}
	status, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(child)).Output()
	if err != nil || strings.HasPrefix(strings.TrimSpace(string(status)), "Z") {
		t.Fatalf("normal shell exit killed background service: %s %v", status, err)
	}
}

func TestDirectTerminalCleanupHandlesStartRaceAndWaitDeadline(t *testing.T) {
	command := exec.Command("/bin/sh", "-c", "exit 0")
	if err := killTerminalGroup(command); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("unstarted command: %v", err)
	}
	done := make(chan struct{})
	close(done)
	if err := stopDirectTerminal(command, false, done); err != nil {
		t.Fatal(err)
	}
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
	if err := killTerminalGroup(command); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("completed command group: %v", err)
	}
	if err := stopDirectTerminal(command, true, make(chan struct{})); err == nil {
		t.Fatal("unfinished Wait reported successful shutdown")
	}
}

func TestBrokerRemovesUnstartedSession(t *testing.T) {
	broker := &Broker{sessions: map[string]*session{}}
	value := &session{broker: broker}
	broker.sessions["terminal"] = value
	broker.remove("terminal", value)
	if len(broker.sessions) != 0 || !value.closed {
		t.Fatal("unstarted session was not removed")
	}
}
