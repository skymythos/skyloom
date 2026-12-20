package agentsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestForceQuiesceKillsActiveNativeAndPreservesOtherConversation(t *testing.T) {
	manager := quiesceManager(t, nil)
	runQuiesceFixture(t, manager, "other", "", "other-turn")
	manager.mu.Lock()
	other := manager.live[key("ws-1", "other")]
	manager.mu.Unlock()
	input := quiesceRunInput("target", "", "active-turn")
	input.Prompt, input.ActionMode = "permission", "confirm_each"
	entered, finished := make(chan struct{}), make(chan error, 1)
	var once sync.Once
	go func() {
		finished <- manager.Run(t.Context(), "user-1", 7, input, func(event api.Event) error {
			if event.Kind == "permission" {
				once.Do(func() { close(entered) })
			}
			return nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("native permission wait did not start")
	}
	manager.mu.Lock()
	target := manager.live[key("ws-1", "target")]
	manager.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	release, err := manager.ForceQuiesceConversation(ctx, "ws-1", "target")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	<-finished
	select {
	case <-target.exited:
	default:
		t.Fatal("permanent deletion returned before native process exit")
	}
	assertNativeStillAlive(t, other)
	if _, _, err = manager.beginConversationRun(t.Context(), "ws-1", "target"); !errors.Is(err, processes.ErrBusy) {
		t.Fatalf("new Run crossed purge reservation: %v", err)
	}
	if err = manager.PurgeConversation(ctx, "ws-1", "target"); err != nil {
		t.Fatalf("stopped conversation could not be purged: %v", err)
	}
}

func TestForceQuiesceCancelsDirectoryResolutionBeforeNativeStartup(t *testing.T) {
	entered := make(chan struct{})
	manager := quiesceManager(t, func(ctx context.Context, _, _ string) (string, error) {
		close(entered)
		<-ctx.Done()
		return "", ctx.Err()
	})
	finished := make(chan error, 1)
	go func() {
		finished <- manager.Run(t.Context(), "user-1", 7, quiesceRunInput("target", "", "turn"), func(api.Event) error { return nil })
	}()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	release, err := manager.ForceQuiesceConversation(ctx, "ws-1", "target")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = <-finished; err == nil {
		t.Fatal("canceled resolution unexpectedly executed")
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if len(manager.live) != 0 || len(manager.state.Conversations) != 0 || manager.conversationRuns[key("ws-1", "target")] != 0 {
		t.Fatal("late Run recreated session state")
	}
}

func TestForceQuiesceFailureReleasesReservationForRetry(t *testing.T) {
	t.Parallel()
	manager := quiesceManager(t, nil)
	native := &runtime{workspaceID: "ws-1", conversationID: "target", exited: make(chan struct{})}
	manager.live[key("ws-1", "target")] = native
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := manager.ForceQuiesceConversation(ctx, "ws-1", "target"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if manager.live[key("ws-1", "target")] != native {
		t.Fatal("unproven process was forgotten")
	}
	close(native.exited)
	release, err := manager.ForceQuiesceConversation(t.Context(), "ws-1", "target")
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
}

type processExitOnlyPrompt struct {
	port.Session
	entered chan struct{}
	exited  <-chan struct{}
}

func (p processExitOnlyPrompt) Prompt(context.Context, string) (port.Result, error) {
	close(p.entered)
	<-p.exited
	return port.Result{}, errors.New("native process exited")
}

func TestForceQuiesceKillsNativeWhilePromptIgnoresCancellationAndHoldsMutex(t *testing.T) {
	manager := quiesceManager(t, nil)
	runQuiesceFixture(t, manager, "target", "", "warm-up")
	manager.mu.Lock()
	native := manager.live[key("ws-1", "target")]
	manager.mu.Unlock()
	t.Cleanup(func() { killProcessGroup(native.command) })
	entered := make(chan struct{})
	native.session = processExitOnlyPrompt{Session: native.session, entered: entered, exited: native.exited}
	finished := make(chan error, 1)
	go func() {
		finished <- manager.Run(t.Context(), "user-1", 7, quiesceRunInput("target", "", "blocked-prompt"), func(api.Event) error { return nil })
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("blocking native Prompt did not start")
	}
	stopped := make(chan error, 1)
	go func() {
		release, err := manager.ForceQuiesceConversation(t.Context(), "ws-1", "target")
		if err == nil {
			release()
		}
		stopped <- err
	}()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("force kill waited for the Prompt mutex")
	}
	<-finished
	select {
	case <-native.exited:
	default:
		t.Fatal("native process survived force deletion")
	}
}

func TestForceQuiesceWaitsForNativeProcessExitDuringACPInitialize(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "blocked-initialize.py")
	program := "import json,os,sys,time\nfor line in sys.stdin:\n message=json.loads(line)\n if message.get('method')=='initialize':\n  open(os.path.join(os.getcwd(),'initializing'),'w').write('started')\n  while True: time.sleep(1)\n"
	if err := os.WriteFile(script, []byte(program), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	finished := make(chan error, 1)
	go func() {
		finished <- manager.Run(t.Context(), "user-1", 7, quiesceRunInput("target", "", "initializing-turn"), func(api.Event) error { return nil })
	}()
	starting := awaitInitializingNative(t, manager, filepath.Join(root, "sessions", "ws-1", "target", "initializing"), finished)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	release, err := manager.ForceQuiesceConversation(ctx, "ws-1", "target")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	<-finished
	select {
	case <-starting.exited:
	default:
		t.Fatal("initialize failure released deletion before real process exit")
	}
}

func awaitInitializingNative(t *testing.T, manager *Manager, marker string, finished <-chan error) *runtime {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(3 * time.Second)
	for {
		if data, err := os.ReadFile(marker); err == nil && string(data) == "started" {
			break
		}
		select {
		case err := <-finished:
			t.Fatalf("native execution ended before ACP initialize marker: %v", err)
		case <-deadline:
			t.Fatal("native ACP initialize request did not reach the process")
		case <-ticker.C:
		}
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	var starting *runtime
	for candidate := range manager.startingRuntimes {
		starting = candidate
	}
	live := len(manager.live)
	if starting == nil || live != 0 {
		t.Fatal("test did not capture an initializing process before live publication")
	}
	return starting
}
