package browser

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimefeature"
	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

func TestHelpAndInvalidArgumentsNeverCreateFeatureState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	t.Setenv("FUSION_RUNTIME_FEATURE_ROOT", root)
	for _, args := range [][]string{{"--help"}, {"serve", "--help"}, {"serve", "unexpected"}, {"serve", "--unknown"}} {
		command := NewCommand()
		command.SetOut(io.Discard)
		command.SetErr(io.Discard)
		command.SetArgs(args)
		_ = command.Execute()
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Fatalf("%v created feature state", args)
		}
	}
}

type cachedDriver struct {
	active  atomic.Int32
	started chan struct{}
	modes   chan string
}

func (*cachedDriver) Version() string { return "test" }
func (*cachedDriver) Installed() bool { return true }
func (*cachedDriver) Install(context.Context, func(int64, int64)) error {
	panic("cached browser downloaded")
}
func (d *cachedDriver) Run(ctx context.Context, mode string, ready func()) error {
	d.active.Add(1)
	defer d.active.Add(-1)
	ready()
	if d.modes != nil {
		d.modes <- mode
	}
	close(d.started)
	<-ctx.Done()
	return ctx.Err()
}
func (*cachedDriver) Uninstall() error { return nil }

func TestForegroundServiceCancelsBrowserAndRetainsStoppedIntent(t *testing.T) {
	root := t.TempDir()
	driver := &cachedDriver{started: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveWithDriver(ctx, root, driver, contract.ModeHeadless, io.Discard) }()
	select {
	case <-driver.started:
	case <-time.After(3 * time.Second):
		t.Fatal("browser did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("browser service did not stop")
	}
	if driver.active.Load() != 0 {
		t.Fatal("service leaked browser")
	}
	raw, err := os.ReadFile(filepath.Join(root, "state.json"))
	var state struct {
		Desired string `json:"desired"`
	}
	if err != nil || json.Unmarshal(raw, &state) != nil || state.Desired != "stopped" {
		t.Fatal("service retained running intent")
	}
}

// headed 是显式启动意图：既要传给运行中的 worker，也要持久化供下次恢复。
func TestHeadedModeIsPersistedInFeatureState(t *testing.T) {
	root := t.TempDir()
	driver := &cachedDriver{started: make(chan struct{}), modes: make(chan string, 1)}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serveWithDriver(ctx, root, driver, contract.ModeHeaded, io.Discard) }()
	select {
	case <-driver.started:
	case <-time.After(3 * time.Second):
		t.Fatal("headed browser did not start")
	}
	if mode := <-driver.modes; mode != contract.ModeHeaded {
		t.Fatalf("worker mode = %q", mode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("headed browser service did not stop")
	}
	raw, err := os.ReadFile(filepath.Join(root, "state.json"))
	var state struct {
		Status contract.Status `json:"status"`
	}
	if err != nil || json.Unmarshal(raw, &state) != nil || state.Status.Mode != contract.ModeHeaded {
		t.Fatalf("persisted mode = %q, err=%v", state.Status.Mode, err)
	}
}

func TestForegroundServiceCannotReplaceManagedBrowser(t *testing.T) {
	root := t.TempDir()
	driver := &cachedDriver{started: make(chan struct{})}
	manager, err := runtimefeature.Open(t.Context(), root, driver)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := serveWithDriver(t.Context(), root, driver, contract.ModeHeadless, io.Discard); err == nil {
		t.Fatal("replaced managed browser")
	}
	if driver.active.Load() != 0 {
		t.Fatal("duplicate service started browser")
	}
}

func TestCanceledServeAndRootSelection(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FUSION_RUNTIME_FEATURE_ROOT", root)
	got, err := featureRoot()
	if err != nil || got != root {
		t.Fatal("explicit root ignored")
	}
	command := NewCommand()
	command.SetOut(io.Discard)
	command.SetErr(io.Discard)
	command.SetArgs([]string{"serve"})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	command.SetContext(ctx)
	if err := command.Execute(); err == nil {
		t.Fatal("canceled startup reported success")
	}
	t.Setenv("FUSION_RUNTIME_FEATURE_ROOT", "")
	if got, err := featureRoot(); err != nil || got == "" {
		t.Fatal("default root missing")
	}
}

type crashedDriver struct{ cachedDriver }

func (*crashedDriver) Run(context.Context, string, func()) error {
	return errors.New("crash before readiness")
}

func TestForegroundStartupFailureReturnsWithoutHoldingCacheLock(t *testing.T) {
	root := t.TempDir()
	driver := &crashedDriver{}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := serveWithDriver(ctx, root, driver, contract.ModeHeaded, io.Discard); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("startup failure was not reported promptly: %v", err)
	}
	manager, err := runtimefeature.Open(t.Context(), root, driver)
	if err != nil {
		t.Fatal("failed service retained the manager lock", err)
	}
	manager.Close()
	if err := serveWithDriver(t.Context(), "relative-root", driver, contract.ModeHeaded, io.Discard); err == nil {
		t.Fatal("invalid service root accepted")
	}
}

func TestMissingHomeFailsBeforeInstalling(t *testing.T) {
	t.Setenv("FUSION_RUNTIME_FEATURE_ROOT", "")
	t.Setenv("HOME", "")
	if _, err := featureRoot(); err == nil {
		t.Fatal("missing persistent home accepted")
	}
	if err := serveBrowser(t.Context(), contract.ModeHeadless, io.Discard); err == nil {
		t.Fatal("service started without persistent home")
	}
}
