package agentsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func testSessionPollUntil(t *testing.T, timeout, interval time.Duration, check func() bool, onTimeout func()) {
	t.Helper()
	if check() {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if check() {
				return
			}
		case <-timer.C:
			if check() {
				return
			}
			onTimeout()
			return
		}
	}
}

func waitCapacityWaiters(t *testing.T, manager *Manager, wanted int) {
	t.Helper()
	testSessionPollUntil(t, 2*time.Second, 5*time.Millisecond, func() bool {
		manager.mu.Lock()
		count := len(manager.capacityWaiters)
		manager.mu.Unlock()
		return count == wanted
	}, func() {
		t.Fatalf("capacity waiters never reached %d", wanted)
	})
}

func TestNativeCapacityWaitsFairlyAndCancellationReleasesQueue(t *testing.T) {
	t.Parallel()
	manager := &Manager{cfg: Config{MaxLiveSessions: 1}, live: map[string]*runtime{}, starting: 1}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	first := make(chan error, 1)
	second := make(chan error, 1)
	go func() { first <- manager.ensureLiveCapacity(ctx, "first", "turn-first") }()
	waitCapacityWaiters(t, manager, 1)
	go func() { second <- manager.ensureLiveCapacity(ctx, "second", "turn-second") }()
	waitCapacityWaiters(t, manager, 2)
	manager.mu.Lock()
	manager.starting = 0
	manager.mu.Unlock()
	select {
	case err := <-first:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("first waiter did not acquire capacity")
	}
	select {
	case err := <-second:
		t.Fatalf("second waiter bypassed reservation: %v", err)
	default:
	}
	manager.mu.Lock()
	if manager.starting != 1 {
		t.Fatalf("reservations=%d", manager.starting)
	}
	manager.starting = 0
	manager.mu.Unlock()
	select {
	case err := <-second:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("second waiter did not acquire released capacity")
	}
	waitCapacityWaiters(t, manager, 0)
	manager.mu.Lock()
	manager.starting = 1
	manager.mu.Unlock()
	cancelled, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- manager.ensureLiveCapacity(cancelled, "cancelled", "turn-cancelled") }()
	waitCapacityWaiters(t, manager, 1)
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait = %v", err)
	}
	waitCapacityWaiters(t, manager, 0)
}

func TestProjectCapacityCountsBusyNativeSessions(t *testing.T) {
	t.Parallel()
	manager := &Manager{cfg: Config{MaxLiveSessions: 3}, live: map[string]*runtime{
		"a": {workspaceID: "ws", conversationID: "one", busy: true},
		"b": {workspaceID: "ws", conversationID: "two", busy: false},
		"c": {workspaceID: "elsewhere", conversationID: "three", busy: true},
	}, starting: 0, capacityWaiters: []*capacityWaiter{{key: "four", turnID: "other"}, {key: key("ws", "one"), turnID: "waiting"}}}
	actual := manager.ProjectCapacity(t.Context(), "ws", []string{"one", "two"}, nil)
	if !actual.Known || actual.Limit != 3 || actual.Live != 3 || actual.Busy != 2 || actual.ProjectBusy != 1 || actual.Waiting != 2 || actual.ProjectQueued != 1 || actual.Available != 1 {
		t.Fatalf("capacity = %+v", actual)
	}
}

func TestProjectCapacityDeduplicatesQueuedAndWaitingTurns(t *testing.T) {
	t.Parallel()
	manager := &Manager{cfg: Config{MaxLiveSessions: 1}, live: map[string]*runtime{}, capacityWaiters: []*capacityWaiter{
		{key: key("ws", "one"), turnID: "queued-and-waiting"},
		{key: key("ws", "one"), turnID: "running-but-waiting"},
		{key: key("ws", "one"), turnID: "running-but-waiting"},
		{key: key("ws", "other"), turnID: "other-project"},
	}}
	actual := manager.ProjectCapacity(t.Context(), "ws", []string{"one"}, []string{"queued-and-waiting", "queued-only"})
	if actual.ProjectQueued != 3 || actual.Waiting != 4 {
		t.Fatalf("capacity = %+v", actual)
	}
}

func TestRunWithAdmissionWaitsForRealCapacityBeforeCallbackAndUsesFreshRequest(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, MaxLiveSessions: 1,
		Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	}()
	input := api.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7,
		Model: api.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "cancel", ActionMode: "automatic"}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- manager.RunWithAdmission(ctx, "user-1", 7, input, func() (api.RunRequest, error) { return input, nil }, func(api.Event) error { return nil })
	}()
	firstPrompt := filepath.Join(root, "sessions", "ws-1", "conv-1", "turn.txt")
	testSessionPollUntil(t, 3*time.Second, 5*time.Millisecond, func() bool {
		raw, readErr := os.ReadFile(firstPrompt)
		return readErr == nil && strings.Contains(string(raw), "cancel\n")
	}, func() {})
	if _, err := os.Stat(firstPrompt); err != nil {
		t.Fatalf("first native session did not start: %v", err)
	}
	second := input
	second.ConversationID, second.TurnID, second.Prompt = "conv-2", "turn-2", "stale"
	admitted := make(chan struct{}, 1)
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- manager.RunWithAdmission(t.Context(), "user-1", 7, second, func() (api.RunRequest, error) {
			admitted <- struct{}{}
			fresh := second
			fresh.Prompt = "fresh"
			return fresh, nil
		}, func(api.Event) error { return nil })
	}()
	waitCapacityWaiters(t, manager, 1)
	select {
	case <-admitted:
		t.Fatal("admission callback ran while first native session was busy")
	default:
	}
	cancel()
	select {
	case <-firstDone:
	case <-time.After(3 * time.Second):
		t.Fatal("first native run did not stop")
	}
	select {
	case <-admitted:
	case <-time.After(3 * time.Second):
		t.Fatal("admission callback did not run after capacity was released")
	}
	select {
	case err := <-secondDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("admitted native run did not finish")
	}
	raw, err := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-2", "turn.txt"))
	if err != nil || string(raw) != "fresh\n" {
		t.Fatalf("native prompt used stale request: %q %v", raw, err)
	}
}
