package runtimefeature

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

type fakeDriver struct {
	installed atomic.Bool
	installs  atomic.Int32
	started   chan func(int64, int64)
	release   chan struct{}
	running   chan struct{}
	modes     chan string
	fail      atomic.Bool
}

func newFakeDriver() *fakeDriver {
	return &fakeDriver{started: make(chan func(int64, int64), 4), release: make(chan struct{}, 4), running: make(chan struct{}, 4), modes: make(chan string, 8)}
}
func (f *fakeDriver) Version() string { return "test-version" }
func (f *fakeDriver) Installed() bool { return f.installed.Load() }
func (f *fakeDriver) Install(ctx context.Context, progress func(int64, int64)) error {
	f.installs.Add(1)
	f.started <- progress
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-f.release:
		if f.fail.Load() {
			return errors.New("download unavailable")
		}
		f.installed.Store(true)
		return nil
	}
}
func (f *fakeDriver) Run(ctx context.Context, mode string, ready func()) error {
	ready()
	f.modes <- mode
	f.running <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}
func (f *fakeDriver) Uninstall() error { f.installed.Store(false); return nil }

func openFake(t *testing.T, root string, driver Driver) *Manager {
	t.Helper()
	manager, err := Open(t.Context(), root, driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	return manager
}

func apply(t *testing.T, manager *Manager, action, id string) contract.Status {
	t.Helper()
	status, err := manager.Status()
	if err != nil {
		t.Fatal(err)
	}
	result, err := manager.Apply(contract.Command{Action: action, OperationID: id, ExpectedRevision: status.Revision})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func waitState(t *testing.T, manager *Manager, state string) contract.Status {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		value, err := manager.Status()
		if err != nil {
			t.Fatal(err)
		}
		if value.State == state {
			return value
		}
		select {
		case <-timer.C:
			t.Fatalf("want %s, got %+v", state, value)
		case <-ticker.C:
		}
	}
}

// 迟到进度来自已取消的下载，不能覆盖新停止命令；重复旧 enable 也不能重新下载。
func TestDownloadStopFencesLateCallbacksAndOldCommandReplay(t *testing.T) {
	t.Parallel()
	f := newFakeDriver()
	m := openFake(t, t.TempDir(), f)
	initial, _ := m.Status()
	if initial.State != "not_installed" || f.installs.Load() != 0 {
		t.Fatal("default opened browser")
	}
	enabled := apply(t, m, "enable", "enable-one")
	progress := <-f.started
	progress(1024, 4096)
	apply(t, m, "stop", "stop-one")
	progress(4096, 4096)
	stopped := waitState(t, m, "not_installed")
	if stopped.Revision <= enabled.Revision {
		t.Fatal("stop did not advance command revision")
	}
	replayed, err := m.Apply(contract.Command{Action: "enable", OperationID: "enable-one", ExpectedRevision: initial.Revision})
	if err != nil || replayed.Revision != stopped.Revision || replayed.State != stopped.State {
		t.Fatalf("replay=%+v err=%v", replayed, err)
	}
	if f.installs.Load() != 1 {
		t.Fatal("old command restarted download")
	}
}

func TestInstalledCacheSurvivesStopRestartAndManagerRecovery(t *testing.T) {
	t.Parallel()
	f := newFakeDriver()
	root := t.TempDir()
	m := openFake(t, root, f)
	apply(t, m, "enable", "enable")
	<-f.started
	f.release <- struct{}{}
	waitState(t, m, "running")
	apply(t, m, "stop", "stop")
	if !waitState(t, m, "stopped").Installed {
		t.Fatal("stop removed cache")
	}
	apply(t, m, "start", "start")
	waitState(t, m, "running")
	if f.installs.Load() != 1 {
		t.Fatal("cached start downloaded again")
	}
	m.Close()
	recovered := openFake(t, root, f)
	waitState(t, recovered, "running")
	if f.installs.Load() != 1 {
		t.Fatal("recovery downloaded again")
	}
	apply(t, recovered, "uninstall", "remove")
	if waitState(t, recovered, "not_installed").Installed {
		t.Fatal("uninstall kept installation")
	}
}

func TestInterruptedDownloadRequiresExplicitRetry(t *testing.T) {
	t.Parallel()
	f := newFakeDriver()
	root := t.TempDir()
	m := openFake(t, root, f)
	apply(t, m, "enable", "first")
	<-f.started
	m.Close()
	m = openFake(t, root, f)
	status := waitState(t, m, "failed")
	if status.ErrorCode != "installation_interrupted" || f.installs.Load() != 1 {
		t.Fatal("interruption triggered download")
	}
	apply(t, m, "enable", "retry")
	<-f.started
	f.release <- struct{}{}
	waitState(t, m, "running")
}

func TestFailedDownloadCanRetryAndCommandsAreFenced(t *testing.T) {
	t.Parallel()
	f := newFakeDriver()
	f.fail.Store(true)
	m := openFake(t, t.TempDir(), f)
	apply(t, m, "enable", "first")
	<-f.started
	f.release <- struct{}{}
	status := waitState(t, m, "failed")
	if status.Installed || status.ErrorCode != "installation_failed" {
		t.Fatal(status)
	}
	for _, input := range []contract.Command{
		{Action: "start", OperationID: "start", ExpectedRevision: status.Revision},
		{Action: "uninstall", OperationID: "first", ExpectedRevision: status.Revision},
		{Action: "stop", OperationID: "stale", ExpectedRevision: status.Revision - 1},
		{Action: "unknown", OperationID: "invalid", ExpectedRevision: status.Revision},
	} {
		if _, err := m.Apply(input); err == nil {
			t.Fatalf("accepted invalid command %+v", input)
		}
	}
	f.fail.Store(false)
	apply(t, m, "enable", "retry")
	<-f.started
	f.release <- struct{}{}
	waitState(t, m, "running")
}

func TestManagerExclusiveLockAndCorruptJournal(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	f := newFakeDriver()
	m := openFake(t, root, f)
	if second, err := Open(t.Context(), root, f); err == nil {
		second.Close()
		t.Fatal("two managers own one cache")
	}
	m.Close()
	if err := os.WriteFile(filepath.Join(root, "state.json"), []byte("bad-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if manager, err := Open(t.Context(), root, f); err == nil {
		manager.Close()
		t.Fatal("corrupt journal was treated as empty")
	}
}

// 模式只在显式 enable/start 时变化；变化必须重启浏览器，重复同一模式不能打断活动页面。
func TestModeSwitchRestartsBrowserAndPersists(t *testing.T) {
	t.Parallel()
	f := newFakeDriver()
	f.installed.Store(true)
	root := t.TempDir()
	m := openFake(t, root, f)
	headless := apply(t, m, "start", "start-headless")
	if headless.Mode != contract.ModeHeadless {
		t.Fatalf("default mode = %q", headless.Mode)
	}
	if got := <-f.modes; got != contract.ModeHeadless {
		t.Fatalf("driver mode = %q", got)
	}
	<-f.running
	waitState(t, m, "running")

	status, _ := m.Status()
	headed, err := m.Apply(contract.Command{Action: "start", OperationID: "start-headed", ExpectedRevision: status.Revision, Mode: contract.ModeHeaded})
	if err != nil || headed.Mode != contract.ModeHeaded {
		t.Fatalf("switch mode = %+v, %v", headed, err)
	}
	if got := <-f.modes; got != contract.ModeHeaded {
		t.Fatalf("restarted driver mode = %q", got)
	}
	<-f.running
	waitState(t, m, "running")

	// 明确同一模式仍是幂等空操作，不能重启活动浏览器。
	status, _ = m.Status()
	repeat, err := m.Apply(contract.Command{Action: "start", OperationID: "start-headed-again", ExpectedRevision: status.Revision, Mode: contract.ModeHeaded})
	if err != nil || repeat.Revision != status.Revision {
		t.Fatalf("same mode restarted browser: %+v %v", repeat, err)
	}
	select {
	case mode := <-f.modes:
		t.Fatalf("unexpected restart with mode %q", mode)
	default:
	}

	apply(t, m, "stop", "stop-headed")
	waitState(t, m, "stopped")
	m.Close()

	recovered := openFake(t, root, f)
	restored, _ := recovered.Status()
	if restored.Mode != contract.ModeHeaded {
		t.Fatalf("restored mode = %q", restored.Mode)
	}
}

func TestModeValidationRejectsUnknownAndStopCarriedMode(t *testing.T) {
	t.Parallel()
	f := newFakeDriver()
	f.installed.Store(true)
	m := openFake(t, t.TempDir(), f)
	if _, err := m.Apply(contract.Command{Action: "start", OperationID: "unknown-mode", ExpectedRevision: 1, Mode: "tablet"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown mode accepted: %v", err)
	}
	if _, err := m.Apply(contract.Command{Action: "stop", OperationID: "stop-with-mode", ExpectedRevision: 1, Mode: contract.ModeHeaded}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("stop accepted a mode: %v", err)
	}
}

func TestLegacyJournalWithoutModeRestoresHeadless(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	f := newFakeDriver()
	f.installed.Store(true)
	legacy := `{"status":{"id":"browser","version":"test-version","state":"stopped","installed":true,"revision":4},"desired":"stopped","operations":[]}`
	if err := os.WriteFile(filepath.Join(root, "state.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	m := openFake(t, root, f)
	status, err := m.Status()
	if err != nil || status.Mode != contract.ModeHeadless {
		t.Fatalf("legacy mode = %q, %v", status.Mode, err)
	}
}
