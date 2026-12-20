package agentsession

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
)

type agentActivitySpy struct {
	*runtimeactivity.Tracker
	mu           sync.Mutex
	registered   []int
	unregistered int
}

func (s *agentActivitySpy) RegisterManagedRoot(pid int) func() {
	s.mu.Lock()
	s.registered = append(s.registered, pid)
	s.mu.Unlock()
	base := s.Tracker.RegisterManagedRoot(pid)
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.unregistered++
			s.mu.Unlock()
			base()
		})
	}
}

func writeFakeProcEntry(t *testing.T, procRoot string, pid, ppid int, comm string) {
	t.Helper()
	dir := filepath.Join(procRoot, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("%d (%s) S %d 1 1 0 -1 4194304 0 0 0 0 0 0 0 0 20 0 1 0 100 0 0", pid, comm, ppid)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStartNativeCommandRegistersAndExemptsIdleCLIProcess(t *testing.T) {
	procRoot := t.TempDir()
	activity := &agentActivitySpy{Tracker: runtimeactivity.New()}
	activity.SetProcRoot(procRoot)

	manager := &Manager{cfg: Config{Activity: activity}}
	cmd := exec.Command("/bin/sh", "-c", "sleep 30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	rt := &runtime{workspaceID: "ws-1", conversationID: "conv-1", exited: make(chan struct{})}
	if err := manager.startNativeCommand(rt, cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.stopFailedNative(t.Context(), rt) })

	pid := cmd.Process.Pid
	writeFakeProcEntry(t, procRoot, pid, os.Getpid(), "codex-acp")
	writeFakeProcEntry(t, procRoot, pid+100000, pid, "mcp-helper")

	snap, err := activity.DetailedSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snap.Active || snap.UserProcessCount != 0 {
		t.Fatalf("idle native CLI was not exempted: %+v", snap)
	}

	if err := manager.stopFailedNative(t.Context(), rt); err != nil {
		t.Fatal(err)
	}
	activity.mu.Lock()
	reg, unreg := len(activity.registered), activity.unregistered
	activity.mu.Unlock()
	if reg != 1 || unreg != 1 || activity.registered[0] != pid {
		t.Fatalf("managed root registration = (%v, %d), want ([%d], 1)", activity.registered, unreg, pid)
	}
}

func TestStartEphemeralProcessRegistersAndExemptsIdleCLIProcess(t *testing.T) {
	procRoot := t.TempDir()
	activity := &agentActivitySpy{Tracker: runtimeactivity.New()}
	activity.SetProcRoot(procRoot)

	manager := &Manager{
		cfg:             Config{Activity: activity},
		sidecarStarting: 1,
		sidecars:        map[*exec.Cmd]struct{}{},
	}
	cmd := exec.Command("/bin/sh", "-c", "sleep 30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	rt := &runtime{exited: make(chan struct{})}
	reserved := true
	if err := manager.startEphemeralProcess(t.Context(), rt, &reserved)(cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.stopEphemeralStartup(rt) })

	pid := cmd.Process.Pid
	writeFakeProcEntry(t, procRoot, pid, os.Getpid(), "claude-acp")
	snap, err := activity.DetailedSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snap.Active || snap.UserProcessCount != 0 {
		t.Fatalf("idle ephemeral CLI was not exempted: %+v", snap)
	}

	manager.stopEphemeralStartup(rt)
	activity.mu.Lock()
	reg, unreg := len(activity.registered), activity.unregistered
	activity.mu.Unlock()
	if reg != 1 || unreg != 1 || activity.registered[0] != pid {
		t.Fatalf("ephemeral registration = (%v, %d), want ([%d], 1)", activity.registered, unreg, pid)
	}
}
