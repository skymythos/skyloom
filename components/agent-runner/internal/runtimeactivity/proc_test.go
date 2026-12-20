package runtimeactivity

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeFakeProc(t *testing.T, root string, pid, ppid int, comm, state string, env []string) {
	t.Helper()
	dir := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("%d (%s) %s %d 1 1 0 -1 4194304 0 0 0 0 0 0 0 0 20 0 1 0 100 0 0", pid, comm, state, ppid)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o600); err != nil {
		t.Fatal(err)
	}
	if env == nil {
		return
	}
	raw := strings.Join(env, "\x00") + "\x00"
	if err := os.WriteFile(filepath.Join(dir, "environ"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDetailedSnapshotMissingProcRootIsIdle(t *testing.T) {
	tracker := New()
	tracker.SetProcRoot(filepath.Join(t.TempDir(), "missing-proc"))
	snap, err := tracker.DetailedSnapshot()
	if err != nil || snap.Active || snap.UserProcessCount != 0 || len(snap.ActiveReasons) != 0 {
		t.Fatalf("missing procRoot snapshot = %+v, err = %v", snap, err)
	}
	tracker.SetProcRoot("")
	snap, err = tracker.DetailedSnapshot()
	if err != nil || snap.Active || snap.UserProcessCount != 0 {
		t.Fatalf("empty procRoot snapshot = %+v, err = %v", snap, err)
	}
}

func TestDetailedSnapshotParsesWeirdCommAndIgnoresZombiesAndSelf(t *testing.T) {
	proc := t.TempDir()
	tracker := New()
	tracker.SetProcRoot(proc)
	if err := os.MkdirAll(filepath.Join(proc, "self"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proc, "999"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "999", "stat"), []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeFakeProc(t, proc, 1, 0, "init", "S", nil)
	writeFakeProc(t, proc, os.Getpid(), 1, "agent-runner", "S", nil)
	writeFakeProc(t, proc, 200, 1, "my (weird) zombie", "Z", nil)
	writeFakeProc(t, proc, 201, 1, "my (dead) proc", "X", nil)

	snap, err := tracker.DetailedSnapshot()
	if err != nil || snap.Active || snap.UserProcessCount != 0 {
		t.Fatalf("expected idle when only init/self/zombies exist, got %+v, err = %v", snap, err)
	}

	writeFakeProc(t, proc, 202, 1, "my (weird) cmd", "S", nil)
	snap, err = tracker.DetailedSnapshot()
	if err != nil || !snap.Active || snap.UserProcessCount != 1 || !slices.Equal(snap.ActiveReasons, []string{"user_process"}) {
		t.Fatalf("weird comm active snapshot = %+v, err = %v", snap, err)
	}
}

func TestDetailedSnapshotManagedRootAndIntegratedTerminals(t *testing.T) {
	proc := t.TempDir()
	tracker := New()
	tracker.SetProcRoot(proc)

	writeFakeProc(t, proc, 100, os.Getpid(), "code-server", "S", nil)
	writeFakeProc(t, proc, 101, 100, "node", "S", nil)
	writeFakeProc(t, proc, 102, 101, "ptyHost", "S", nil)
	writeFakeProc(t, proc, 103, 102, "zsh", "S", []string{"PATH=/usr/bin", "TERM_PROGRAM=vscode"})
	writeFakeProc(t, proc, 104, 102, "bash", "S", []string{"VSCODE_INJECTION=1"})
	writeFakeProc(t, proc, 105, 102, "sh", "S", []string{"FUSION_PROCESS_ORIGIN=user"})
	writeFakeProc(t, proc, 106, 103, "defunct-cmd", "Z", nil)
	unregister := tracker.RegisterManagedRoot(100)
	defer unregister()

	snap, err := tracker.DetailedSnapshot()
	if err != nil || snap.Active || snap.UserProcessCount != 0 {
		t.Fatalf("idle managed root + empty integrated shells = %+v, err = %v", snap, err)
	}

	writeFakeProc(t, proc, 107, 105, "python3", "S", []string{"FUSION_PROCESS_ORIGIN=user"})
	snap, err = tracker.DetailedSnapshot()
	if err != nil || !snap.Active || snap.UserProcessCount != 1 || !slices.Equal(snap.ActiveReasons, []string{"user_process"}) {
		t.Fatalf("busy integrated shell snapshot = %+v, err = %v", snap, err)
	}
}

func TestDetailedSnapshotInteractiveShellAndIdempotentUnregister(t *testing.T) {
	proc := t.TempDir()
	tracker := New()
	tracker.SetProcRoot(proc)
	tracker.RegisterManagedRoot(0)()
	tracker.RegisterInteractiveShell(-1)()

	writeFakeProc(t, proc, 300, os.Getpid(), "zsh", "S", nil)
	writeFakeProc(t, proc, 301, 300, "old-cmd", "Z", nil)
	unregister := tracker.RegisterInteractiveShell(300)

	snap, err := tracker.DetailedSnapshot()
	if err != nil || snap.Active || snap.UserProcessCount != 0 {
		t.Fatalf("empty interactive shell should be idle: %+v, err = %v", snap, err)
	}

	writeFakeProc(t, proc, 302, 300, "sleep", "S", nil)
	snap, err = tracker.DetailedSnapshot()
	if err != nil || !snap.Active || snap.UserProcessCount != 1 {
		t.Fatalf("busy interactive shell = %+v, err = %v", snap, err)
	}

	unregister()
	unregister()
	// Now 300 itself is no longer registered, so both 300 and 302 are unowned user processes.
	snap, err = tracker.DetailedSnapshot()
	if err != nil || !snap.Active || snap.UserProcessCount != 2 {
		t.Fatalf("after unregister snapshot = %+v, err = %v", snap, err)
	}
}

func TestDetailedSnapshotNohupTmuxAndHandlerResponse(t *testing.T) {
	proc := t.TempDir()
	tracker := New()
	tracker.SetProcRoot(proc)

	writeFakeProc(t, proc, 400, 1, "nohup", "S", nil)
	writeFakeProc(t, proc, 401, 1, "tmux: server", "S", nil)
	writeFakeProc(t, proc, 402, 401, "zsh", "S", nil)
	if err := os.WriteFile(filepath.Join(proc, "400", "cmdline"), []byte("secret-token\x00--flag"), 0o600); err != nil {
		t.Fatal(err)
	}

	handler := Handler("owner-1", 9, tracker)
	req := httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil)
	req.Header.Set("X-Forwarded-User", "owner-1")
	req.Header.Set("X-Fusion-Runtime-Generation", "9")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handler status = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret-token") || strings.Contains(rec.Body.String(), "nohup") {
		t.Fatalf("handler leaked command arguments: %s", rec.Body.String())
	}
	var payload DetailedSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.Active || payload.UserProcessCount != 3 || !slices.Equal(payload.ActiveReasons, []string{"user_process"}) {
		t.Fatalf("handler payload = %+v", payload)
	}
}

func TestDetailedSnapshotManualSourceSkipsProcAndRecordsTransitions(t *testing.T) {
	start := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	now := start
	proc := t.TempDir()
	writeFakeProc(t, proc, 500, 1, "sleep", "S", nil)

	sourceActive := true
	tracker := New(func() (bool, error) { return sourceActive, nil })
	tracker.now, tracker.last = func() time.Time { return now }, start
	tracker.SetProcRoot(proc)

	snap, err := tracker.DetailedSnapshot()
	if err != nil || !snap.Active || snap.UserProcessCount != 0 || !slices.Equal(snap.ActiveReasons, []string{"source"}) {
		t.Fatalf("source active snapshot = %+v, err = %v", snap, err)
	}

	done := tracker.Begin()
	snap, err = tracker.DetailedSnapshot()
	if err != nil || !snap.Active || !slices.Equal(snap.ActiveReasons, []string{"manual", "source"}) {
		t.Fatalf("manual+source snapshot = %+v, err = %v", snap, err)
	}
	done()

	sourceActive = false
	_ = os.RemoveAll(filepath.Join(proc, "500"))
	now = now.Add(time.Minute)
	snap, err = tracker.DetailedSnapshot()
	if err != nil || snap.Active || !snap.LastActivityAt.Equal(now) {
		t.Fatalf("transition to idle snapshot = %+v, err = %v", snap, err)
	}
}
