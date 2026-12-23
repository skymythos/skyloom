package browserpreview

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

type agentTestDriver struct {
	use      func(context.Context, sessiontools.BrowserInput) (sessiontools.BrowserResult, error)
	manual   atomic.Int32
	viewOnly func(context.Context, bool) error
}

func (*agentTestDriver) Installed() bool { return true }
func (d *agentTestDriver) Run(ctx context.Context, _ string, _ runnerv1.BrowserPreviewCommand, _ func(int64, int64), ready func(Runtime)) error {
	ready(Runtime{UseBrowser: d.use, SetViewOnly: d.viewOnly, Control: func(context.Context, runnerv1.BrowserPreviewCommand) error { d.manual.Add(1); return nil }})
	<-ctx.Done()
	return ctx.Err()
}
func agentTestService(t *testing.T, driver *agentTestDriver) *Service {
	t.Helper()
	s, err := New(Config{Context: t.Context(), Driver: driver, ReconnectGrace: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	startTestSession(t, s)
	return s
}

var agentOperation atomic.Uint64

func agentCommand(t *testing.T, s *Service, action, ws, conv string) (runnerv1.BrowserPreviewStatus, error) {
	t.Helper()
	status := s.Status()
	return s.Apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: action, OperationID: fmt.Sprintf("agent-test-%d", agentOperation.Add(1)), ExpectedRevision: status.Revision, SessionID: status.SessionID, WorkspaceID: ws, ConversationID: conv})
}
func agentEnable(t *testing.T, s *Service, ws, conv string) {
	t.Helper()
	if _, err := agentCommand(t, s, "agent-enable", ws, conv); err != nil {
		t.Fatal(err)
	}
}
func agentUse(t *testing.T, s *Service, ws, conv string) (sessiontools.BrowserResult, error) {
	t.Helper()
	return s.UseBrowser(t.Context(), ws, conv, sessiontools.BrowserInput{Action: "observe"})
}

func TestAgentControlBindsConversationAndBlocksManualCommands(t *testing.T) {
	var calls atomic.Int32
	d := &agentTestDriver{use: func(_ context.Context, in sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		calls.Add(1)
		return sessiontools.BrowserResult{Action: in.Action}, nil
	}}
	s := agentTestService(t, d)
	if _, err := agentUse(t, s, "w", "c"); !errors.Is(err, ErrAgentControl) {
		t.Fatalf("before enable: %v", err)
	}
	agentEnable(t, s, "w", "c")
	status := s.Status()
	if !status.AgentControl || status.AgentWorkspaceID != "w" || status.AgentConversationID != "c" {
		t.Fatalf("binding: %+v", status)
	}
	for _, scope := range [][2]string{{"w", "other"}, {"other", "c"}, {"", "c"}} {
		if _, err := agentUse(t, s, scope[0], scope[1]); !errors.Is(err, ErrAgentControl) {
			t.Fatalf("foreign scope %v: %v", scope, err)
		}
	}
	if result, err := agentUse(t, s, "w", "c"); err != nil || result.Action != "observe" || calls.Load() != 1 {
		t.Fatalf("allowed: %+v %v", result, err)
	}
	for _, command := range []runnerv1.BrowserPreviewCommand{{Action: "navigate", URL: "http://localhost:3000"}, {Action: "text", Text: "hello"}, {Action: "file", WorkspaceID: "w", ConversationID: "c", Scope: "artifacts", Path: "index.html"}} {
		status = s.Status()
		command.OperationID = fmt.Sprintf("manual-%d", agentOperation.Add(1))
		command.ExpectedRevision, command.SessionID = status.Revision, status.SessionID
		if _, err := s.Apply(t.Context(), command); !errors.Is(err, ErrAgentControl) {
			t.Fatalf("manual %s: %v", command.Action, err)
		}
	}
	if d.manual.Load() != 0 {
		t.Fatal("manual command reached driver")
	}
	if _, err := agentCommand(t, s, "agent-disable", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := agentUse(t, s, "w", "c"); !errors.Is(err, ErrAgentControl) {
		t.Fatalf("after disable: %v", err)
	}
}

func TestAgentTakeoverCancelsAndWaitsForInFlightCall(t *testing.T) {
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	d := &agentTestDriver{use: func(ctx context.Context, _ sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		return sessiontools.BrowserResult{}, ctx.Err()
	}}
	s := agentTestService(t, d)
	agentEnable(t, s, "w", "c")
	call := make(chan error, 1)
	go func() {
		_, err := s.UseBrowser(t.Context(), "w", "c", sessiontools.BrowserInput{Action: "observe"})
		call <- err
	}()
	waitAgentSignal(t, entered)
	takeover := make(chan error, 1)
	go func() { _, err := agentCommand(t, s, "agent-disable", "", ""); takeover <- err }()
	waitAgentSignal(t, cancelled)
	select {
	case err := <-takeover:
		t.Fatalf("takeover returned before operation exit: %v", err)
	default:
	}
	if s.Status().AgentControl {
		t.Fatal("control not revoked before waiting")
	}
	close(release)
	if err := <-call; !errors.Is(err, context.Canceled) {
		t.Fatalf("call: %v", err)
	}
	if err := <-takeover; err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if _, err := agentUse(t, s, "w", "c"); !errors.Is(err, ErrAgentControl) {
		t.Fatalf("late action: %v", err)
	}
}
func waitAgentSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for agent action")
	}
}

func TestAgentLeaseOnlyProtectsMatchingBinding(t *testing.T) {
	d := &agentTestDriver{use: func(context.Context, sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		return sessiontools.BrowserResult{Action: "observe"}, nil
	}}
	s := agentTestService(t, d)
	other := s.HoldAgent("w", "other")
	agentEnable(t, s, "w", "c")
	if s.Active() {
		t.Fatal("foreign hold protected session")
	}
	matching := s.HoldAgent("w", "c")
	if !s.Active() {
		t.Fatal("matching hold did not protect session")
	}
	s.expire(time.Now().Add(time.Hour))
	if s.Status().State != "running" {
		t.Fatal("matching hold did not prevent expiry")
	}
	matching()
	matching()
	if s.Active() {
		t.Fatal("released hold remained active")
	}
	s.expire(time.Now().Add(time.Hour))
	awaitState(t, s, "stopped")
	other()
}

func TestAgentAuthorizationDoesNotSurviveBrowserRestart(t *testing.T) {
	d := &agentTestDriver{use: func(context.Context, sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		return sessiontools.BrowserResult{Action: "observe"}, nil
	}}
	s := agentTestService(t, d)
	agentEnable(t, s, "w", "c")
	if _, err := agentCommand(t, s, "stop", "", ""); err != nil {
		t.Fatal(err)
	}
	awaitState(t, s, "stopped")
	status := s.Status()
	_, err := s.Apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "reopen-agent", ExpectedRevision: status.Revision})
	if err != nil {
		t.Fatal(err)
	}
	status = awaitState(t, s, "running")
	if status.AgentControl || status.AgentWorkspaceID != "" || status.AgentConversationID != "" {
		t.Fatalf("stale control: %+v", status)
	}
	if _, err := agentUse(t, s, "w", "c"); !errors.Is(err, ErrAgentControl) {
		t.Fatalf("stale access: %v", err)
	}
}

func TestAgentUnsupportedAndFailedDriver(t *testing.T) {
	unsupported := agentTestService(t, &agentTestDriver{})
	if _, err := agentCommand(t, unsupported, "agent-enable", "w", "c"); !errors.Is(err, ErrAgentUnsupported) {
		t.Fatalf("enable: %v", err)
	}
	if _, err := agentUse(t, unsupported, "w", "c"); !errors.Is(err, ErrAgentUnsupported) {
		t.Fatalf("use: %v", err)
	}
	failure := errors.New("driver failed")
	s := agentTestService(t, &agentTestDriver{use: func(context.Context, sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		return sessiontools.BrowserResult{}, failure
	}})
	agentEnable(t, s, "w", "c")
	if _, err := agentUse(t, s, "w", "c"); !errors.Is(err, failure) {
		t.Fatalf("failure hidden: %v", err)
	}
}

func TestAgentCanceledQueuedCallNeverExecutes(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s := agentTestService(t, &agentTestDriver{use: func(ctx context.Context, _ sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return sessiontools.BrowserResult{Action: "observe"}, ctx.Err()
	}})
	agentEnable(t, s, "w", "c")
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.UseBrowser(t.Context(), "w", "c", sessiontools.BrowserInput{Action: "observe"})
	}()
	waitAgentSignal(t, entered)
	ctx, cancel := context.WithCancel(t.Context())
	waiting := make(chan error, 1)
	go func() {
		_, err := s.UseBrowser(ctx, "w", "c", sessiontools.BrowserInput{Action: "observe"})
		waiting <- err
	}()
	cancel()
	if err := <-waiting; !errors.Is(err, context.Canceled) {
		t.Fatalf("queued cancel: %v", err)
	}
	close(release)
	waitAgentSignal(t, done)
	for range 100 {
		_, err := s.UseBrowser(ctx, "w", "c", sessiontools.BrowserInput{Action: "observe"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled call: %v", err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("cancelled call executed; calls=%d", calls.Load())
	}
}

func TestServiceCloseCancelsAndWaitsForAgentCall(t *testing.T) {
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s := agentTestService(t, &agentTestDriver{use: func(ctx context.Context, _ sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return sessiontools.BrowserResult{}, ctx.Err()
	}})
	agentEnable(t, s, "w", "c")
	callDone := make(chan struct{})
	go func() {
		defer close(callDone)
		_, _ = s.UseBrowser(t.Context(), "w", "c", sessiontools.BrowserInput{Action: "observe"})
	}()
	waitAgentSignal(t, entered)
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	waitAgentSignal(t, canceled)
	select {
	case <-closed:
		t.Fatal("Close returned while agent operation still running")
	default:
	}
	close(release)
	waitAgentSignal(t, callDone)
	waitAgentSignal(t, closed)
	if _, err := agentUse(t, s, "w", "c"); err == nil {
		t.Fatal("closed service accepted browser use")
	}
}

func assertManualBlocked(t *testing.T, s *Service, d *agentTestDriver) {
	t.Helper()
	for _, command := range []runnerv1.BrowserPreviewCommand{{Action: "navigate", URL: "http://localhost:3000"}, {Action: "text", Text: "hello"}, {Action: "file", WorkspaceID: "w", ConversationID: "c", Scope: "artifacts", Path: "index.html"}} {
		status := s.Status()
		command.OperationID = fmt.Sprintf("blocked-%d", agentOperation.Add(1))
		command.ExpectedRevision, command.SessionID = status.Revision, status.SessionID
		if _, err := s.Apply(t.Context(), command); !errors.Is(err, ErrAgentControl) {
			t.Fatalf("%s: %v", command.Action, err)
		}
	}
	if d.manual.Load() != 0 {
		t.Fatal("manual action reached driver")
	}
}

func TestAgentTakeoverFailureKeepsViewOnlyUntilRetry(t *testing.T) {
	var restores atomic.Int32
	d := &agentTestDriver{use: func(context.Context, sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		return sessiontools.BrowserResult{Action: "observe"}, nil
	}, viewOnly: func(_ context.Context, enabled bool) error {
		if !enabled && restores.Add(1) == 1 {
			return errors.New("restore failed")
		}
		return nil
	}}
	s := agentTestService(t, d)
	agentEnable(t, s, "w", "c")
	if _, err := agentCommand(t, s, "agent-disable", "", ""); err == nil {
		t.Fatal("restore failure hidden")
	}
	if status := s.Status(); status.AgentControl || !status.AgentViewOnly {
		t.Fatalf("status: %+v", status)
	}
	if _, err := agentUse(t, s, "w", "c"); !errors.Is(err, ErrAgentControl) {
		t.Fatal(err)
	}
	assertManualBlocked(t, s, d)
	if _, err := agentCommand(t, s, "agent-disable", "", ""); err != nil {
		t.Fatal(err)
	}
	if s.Status().AgentViewOnly {
		t.Fatal("retry did not restore manual control")
	}
}

func TestAgentTakeoverCanceledWaitKeepsViewOnlyUntilRetry(t *testing.T) {
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var restores atomic.Int32
	d := &agentTestDriver{use: func(ctx context.Context, _ sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return sessiontools.BrowserResult{}, ctx.Err()
	}, viewOnly: func(_ context.Context, enabled bool) error {
		if !enabled {
			restores.Add(1)
		}
		return nil
	}}
	s := agentTestService(t, d)
	agentEnable(t, s, "w", "c")
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.UseBrowser(t.Context(), "w", "c", sessiontools.BrowserInput{Action: "observe"})
	}()
	waitAgentSignal(t, entered)
	ctx, cancel := context.WithCancel(t.Context())
	status := s.Status()
	result := make(chan error, 1)
	go func() {
		_, err := s.Apply(ctx, runnerv1.BrowserPreviewCommand{Action: "agent-disable", OperationID: "cancel-takeover", ExpectedRevision: status.Revision, SessionID: status.SessionID})
		result <- err
	}()
	waitAgentSignal(t, canceled)
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("takeover: %v", err)
	}
	if status = s.Status(); status.AgentControl || !status.AgentViewOnly || restores.Load() != 0 {
		t.Fatalf("status: %+v restores=%d", status, restores.Load())
	}
	assertManualBlocked(t, s, d)
	close(release)
	waitAgentSignal(t, done)
	assertManualBlocked(t, s, d)
	if _, err := agentCommand(t, s, "agent-disable", "", ""); err != nil {
		t.Fatal(err)
	}
	if s.Status().AgentViewOnly || restores.Load() != 1 {
		t.Fatal("retry did not restore manual control")
	}
}
