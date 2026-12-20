package agentsession

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
)

type diagnosticLifecycleDriver struct {
	port.Driver
	open func(context.Context, port.Open, port.Observer) (port.Session, error)
}

func (d diagnosticLifecycleDriver) Open(ctx context.Context, input port.Open, observer port.Observer) (port.Session, error) {
	return d.open(ctx, input, observer)
}

type diagnosticConfigurationFailure struct {
	port.Session
	stage    string
	calls    []string
	prompted bool
}

func (s *diagnosticConfigurationFailure) SelectModel(ctx context.Context, model string, force bool) error {
	s.calls = append(s.calls, "model")
	if s.stage == "model" {
		return errors.New("fixture rejected model")
	}
	return s.Session.SelectModel(ctx, model, force)
}

func (s *diagnosticConfigurationFailure) SelectActionMode(ctx context.Context, mode string) error {
	s.calls = append(s.calls, mode)
	if s.stage == mode {
		return errors.New("fixture rejected approval mode")
	}
	return s.Session.SelectActionMode(ctx, mode)
}

func (s *diagnosticConfigurationFailure) SelectWorkMode(ctx context.Context, mode string) error {
	s.calls = append(s.calls, mode)
	if s.stage == mode {
		return errors.New("fixture rejected work mode")
	}
	return s.Session.SelectWorkMode(ctx, mode)
}

func (s *diagnosticConfigurationFailure) Prompt(context.Context, string) (port.Result, error) {
	s.prompted = true
	return port.Result{}, errors.New("Prompt must not run after configuration rejection")
}

func TestDiagnosticConfigurationFailureNeverPromptsAndCleansRealProcess(t *testing.T) {
	for index, stage := range []string{"model", "confirm_each", "plan"} {
		t.Run(stage, func(t *testing.T) {
			manager, _, record := diagnosticTestManager(t, "codex")
			driver := manager.native
			var facts diagnosticFacts
			var rejected *diagnosticConfigurationFailure
			manager.native = diagnosticLifecycleDriver{Driver: driver, open: func(ctx context.Context, input port.Open, observer port.Observer) (port.Session, error) {
				session, err := driver.Open(ctx, input, observer)
				if err != nil {
					return nil, err
				}
				facts = diagnosticFacts{Home: input.Home, Cwd: input.WorkDir, PID: input.Command.Process.Pid}
				rejected = &diagnosticConfigurationFailure{Session: session, stage: stage}
				return rejected, nil
			}}
			report, err := manager.Diagnose(t.Context(), diagnosticRequest("inspect"))
			if err == nil || report.Status != "failed" || rejected == nil {
				t.Fatalf("configuration rejection lost: report=%+v err=%v", report, err)
			}
			if rejected.prompted || !reflect.DeepEqual(rejected.calls, []string{"model", "confirm_each", "plan"}[:index+1]) {
				t.Fatalf("configuration fail-close calls=%v prompted=%v", rejected.calls, rejected.prompted)
			}
			if _, err := os.Stat(record); !os.IsNotExist(err) {
				t.Fatalf("native fixture reached Prompt: %v", err)
			}
			assertDiagnosticClean(t, manager, facts)
		})
	}
}

func assertNoEphemeralResources(t *testing.T, manager *Manager) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(manager.cfg.Root, ".agent-sidecars"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary state retained: %v err=%v", entries, err)
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.sidecarStarting != 0 || len(manager.sidecars) != 0 {
		t.Fatalf("capacity leaked: starting=%d active=%d", manager.sidecarStarting, len(manager.sidecars))
	}
}

func TestDiagnosticCommandStartFailureCleansReservationAndDirectories(t *testing.T) {
	manager, _, record := diagnosticTestManager(t, "codex")
	manager.cfg.Commands["codex"] = []string{filepath.Join(t.TempDir(), "missing-native-command")}
	if report, err := manager.Diagnose(t.Context(), diagnosticRequest("inspect")); err == nil || report.Status != "failed" {
		t.Fatalf("failed command accepted: report=%+v err=%v", report, err)
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatalf("missing command reached fixture: %v", err)
	}
	assertNoEphemeralResources(t, manager)
}

func TestDiagnosticStartedProcessFailureRunsStartupCleanup(t *testing.T) {
	manager, _, record := diagnosticTestManager(t, "codex")
	driver := manager.native
	var facts diagnosticFacts
	manager.native = diagnosticLifecycleDriver{Driver: driver, open: func(ctx context.Context, input port.Open, observer port.Observer) (port.Session, error) {
		start := input.Start
		input.Start = func(command *exec.Cmd) error {
			if err := start(command); err != nil {
				return err
			}
			facts = diagnosticFacts{Home: input.Home, Cwd: input.WorkDir, PID: command.Process.Pid}
			return errors.New("fixture failed after command startup")
		}
		return driver.Open(ctx, input, observer)
	}}
	if report, err := manager.Diagnose(t.Context(), diagnosticRequest("inspect")); err == nil || report.Status != "failed" {
		t.Fatalf("startup failure accepted: report=%+v err=%v", report, err)
	}
	if facts.PID <= 0 {
		t.Fatal("test did not start a real native process")
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatalf("failed startup reached Prompt: %v", err)
	}
	assertDiagnosticClean(t, manager, facts)
}

func TestDiagnosticManagerCloseDuringStartupReapsProcessAndReservation(t *testing.T) {
	manager, _, record := diagnosticTestManager(t, "codex")
	driver := manager.native
	ready, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var facts diagnosticFacts
	manager.native = diagnosticLifecycleDriver{Driver: driver, open: func(ctx context.Context, input port.Open, observer port.Observer) (port.Session, error) {
		start := input.Start
		input.Start = func(command *exec.Cmd) error {
			close(ready)
			<-release
			err := start(command)
			if command.Process != nil {
				facts = diagnosticFacts{Home: input.Home, Cwd: input.WorkDir, PID: command.Process.Pid}
			}
			return err
		}
		return driver.Open(ctx, input, observer)
	}}
	go func() { _, err := manager.Diagnose(t.Context(), diagnosticRequest("inspect")); done <- err }()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("native startup did not reach barrier")
	}
	closeErr := manager.Close()
	close(release)
	if closeErr != nil {
		t.Error(closeErr)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("closed manager accepted startup")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not finish after Manager.Close")
	}
	if facts.PID != 0 {
		t.Fatal("closed manager started a late diagnostic process")
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatalf("closed manager reached Prompt: %v", err)
	}
	assertNoEphemeralResources(t, manager)
}

func TestEphemeralDirectoryCollisionPreservesRunningOwner(t *testing.T) {
	manager, _, _ := diagnosticTestManager(t, "codex")
	input, cwd, err := manager.prepareDiagnostic(t.Context(), diagnosticRequest("inspect"))
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.reserveDiagnostic(t.Context()); err != nil {
		t.Fatal(err)
	}
	runtime, root, err := manager.startEphemeral(t.Context(), input, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { manager.stopEphemeralStartup(runtime); _ = os.RemoveAll(root) }()
	home, pid := filepath.Join(root, "home"), runtime.command.Process.Pid
	marker := filepath.Join(root, "owned-by-first-startup")
	if err := os.WriteFile(marker, []byte("keep owner"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := manager.reserveDiagnostic(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.startEphemeral(t.Context(), input, cwd); err == nil {
		t.Fatal("colliding startup unexpectedly succeeded")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "keep owner" {
		t.Fatalf("collision removed existing owner's directory: %v", err)
	}
	if _, err := os.Stat(home); err != nil {
		t.Fatalf("collision removed owner's home: %v", err)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("collision killed owner's process: %v", err)
	}
	manager.mu.Lock()
	active, starting := len(manager.sidecars), manager.sidecarStarting
	manager.mu.Unlock()
	if active != 1 || starting != 0 {
		t.Fatalf("collision changed capacity ownership: active=%d starting=%d", active, starting)
	}
	manager.stopEphemeralStartup(runtime)
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	assertDiagnosticClean(t, manager, diagnosticFacts{Home: home, PID: pid})
}

var _ port.Session = (*diagnosticConfigurationFailure)(nil)
var _ port.Driver = diagnosticLifecycleDriver{}
