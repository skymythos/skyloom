package agentsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func quiesceManager(t *testing.T, resolve func(context.Context, string, string) (string, error)) *Manager {
	t.Helper()
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(fixture), 0o700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}, ResolveWorkingDirectory: resolve})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	return manager
}

func quiesceRunInput(conversation, member, turn string) api.RunRequest {
	return api.RunRequest{WorkspaceID: "ws-1", ConversationID: conversation, MemberID: member, TurnID: turn, RuntimeID: "codex", RuntimeGeneration: 7, Model: api.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "complete", ActionMode: "automatic"}
}

func runQuiesceFixture(t *testing.T, manager *Manager, conversation, member, turn string) string {
	t.Helper()
	var text strings.Builder
	err := manager.Run(t.Context(), "user-1", 7, quiesceRunInput(conversation, member, turn), func(event api.Event) error { text.WriteString(event.Text); return nil })
	if err != nil || !strings.Contains(text.String(), "reply-") {
		t.Fatalf("run=%s %v", text.String(), err)
	}
	return text.String()
}

func TestQuiesceStopsOnlySelectedIdleNativeAndMembersAndPreservesHistory(t *testing.T) {
	manager := quiesceManager(t, nil)
	for _, target := range []struct{ conversation, member string }{{"conv-main", ""}, {"conv-thread", ""}, {"conv-thread", "member-one"}, {"conv-other", ""}} {
		runQuiesceFixture(t, manager, target.conversation, target.member, "turn-one")
	}
	manager.mu.Lock()
	thread, member := manager.live[key("ws-1", "conv-thread")], manager.live[key("ws-1", "conv-thread", "member-one")]
	main, other := manager.live[key("ws-1", "conv-main")], manager.live[key("ws-1", "conv-other")]
	manager.mu.Unlock()
	assertNativeStillAlive(t, thread)
	release, err := manager.QuiesceConversation(t.Context(), "ws-1", "conv-thread")
	if err != nil {
		t.Fatal(err)
	}
	for _, native := range []*runtime{thread, member} {
		select {
		case <-native.exited:
		default:
			t.Fatal("selected native process still alive")
		}
	}
	assertNativeStillAlive(t, main)
	assertNativeStillAlive(t, other)
	manager.mu.Lock()
	nativeID := manager.state.Conversations[key("ws-1", "conv-thread")].NativeSessionID
	manager.mu.Unlock()
	if nativeID == "" {
		t.Fatal("native history was removed")
	}
	if err = manager.Run(t.Context(), "user-1", 7, quiesceRunInput("conv-thread", "", "late-turn"), func(api.Event) error { return nil }); !errors.Is(err, processes.ErrBusy) {
		t.Fatalf("quiescing Run=%v", err)
	}
	release()
	release()
	runQuiesceFixture(t, manager, "conv-thread", "", "turn-two")
	created, err := os.ReadFile(filepath.Join(manager.cfg.Root, "sessions", "ws-1", "conv-thread", "new-sessions"))
	if err != nil || string(created) != "new\nnew\n" {
		t.Fatalf("native history unexpectedly reset: %s %v", created, err)
	}
}

func assertNativeStillAlive(t *testing.T, native *runtime) {
	t.Helper()
	if native == nil {
		t.Fatal("missing native runtime")
	}
	select {
	case <-native.exited:
		t.Fatal("unrelated native process stopped")
	default:
	}
}

func TestQuiesceRejectsRunBeforeItsResolvedDirectoryCanStartNative(t *testing.T) {
	entered, unblock := make(chan struct{}), make(chan struct{})
	root := t.TempDir()
	manager := quiesceManager(t, func(context.Context, string, string) (string, error) { close(entered); <-unblock; return root, nil })
	finished := make(chan error, 1)
	go func() {
		finished <- manager.Run(t.Context(), "user-1", 7, quiesceRunInput("conv-thread", "", "turn-one"), func(api.Event) error { return nil })
	}()
	<-entered
	if _, err := manager.QuiesceConversation(t.Context(), "ws-1", "conv-thread"); !errors.Is(err, processes.ErrBusy) {
		t.Fatalf("late directory Run crossed quiesce: %v", err)
	}
	close(unblock)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	release, err := manager.QuiesceConversation(t.Context(), "ws-1", "conv-thread")
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestQuiesceRejectsBusyAndUnresumableNativeWithoutStoppingThem(t *testing.T) {
	manager := quiesceManager(t, nil)
	runQuiesceFixture(t, manager, "conv-thread", "", "turn-one")
	manager.mu.Lock()
	native := manager.live[key("ws-1", "conv-thread")]
	native.busy = true
	manager.mu.Unlock()
	if _, err := manager.QuiesceConversation(t.Context(), "ws-1", "conv-thread"); !errors.Is(err, processes.ErrBusy) {
		t.Fatal(err)
	}
	manager.mu.Lock()
	native.busy = false
	native.session = &resumeSession{Session: native.session, allowed: false}
	manager.mu.Unlock()
	if _, err := manager.QuiesceConversation(t.Context(), "ws-1", "conv-thread"); !errors.Is(err, processes.ErrResumeUnsupported) {
		t.Fatal(err)
	}
	assertNativeStillAlive(t, native)
}

func TestQuiesceUnprovenStopReturnsUnavailableAndKeepsRuntime(t *testing.T) {
	t.Parallel()
	manager := quiesceManager(t, nil)
	native := &runtime{workspaceID: "ws-1", conversationID: "conv-thread", exited: make(chan struct{})}
	native.session = &resumeSession{allowed: true}
	manager.live[key("ws-1", "conv-thread")] = native
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := manager.QuiesceConversation(ctx, "ws-1", "conv-thread"); !errors.Is(err, processes.ErrUnavailable) {
		t.Fatalf("unproven stop=%v", err)
	}
	if manager.live[key("ws-1", "conv-thread")] != native {
		t.Fatal("unproven process was forgotten")
	}
}
