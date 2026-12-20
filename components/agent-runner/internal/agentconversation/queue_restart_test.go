package agentconversation

import (
	"context"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"sync/atomic"
	"testing"
	"time"
)

type queueRestartExecutor struct {
	calls     atomic.Int32
	delivered chan native.RunRequest
}

func (e *queueRestartExecutor) Run(_ context.Context, q native.RunRequest, emit func(native.Event) error) error {
	e.calls.Add(1)
	e.delivered <- q
	return emit(native.Event{Sequence: 1, Kind: "completed", Text: "done"})
}
func (*queueRestartExecutor) Permission(context.Context, native.PermissionResponse) error { return nil }
func restartFixture(t *testing.T) (*Store, *Server, *queueRestartExecutor, api.Request) {
	t.Helper()
	store := openTest(t)
	source := fixture("restart")
	if _, _, err := store.Accept(t.Context(), source, "original"); err != nil {
		t.Fatal(err)
	}
	state, err := store.ControlQueue(t.Context(), "workspace", "restart", api.QueueControl{Action: "pause", ExpectedQueueRevision: 1})
	if err != nil || !state.Paused {
		t.Fatal(err)
	}
	executor := &queueRestartExecutor{delivered: make(chan native.RunRequest, 4)}
	server, err := NewServer(t.Context(), store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	request := api.Request{Operation: "start", WorkspaceID: "workspace", ConversationID: "restart", TurnID: source.Turn.ID, Accept: &source, Native: &native.RunRequest{WorkspaceID: "workspace", ConversationID: "restart", TurnID: source.Turn.ID, RuntimeGeneration: 7, RuntimeID: "codex", Prompt: "original", TimeoutSeconds: 5}}
	return store, server, executor, request
}
func TestQueuedRestartSurvivesRequestCancellationAndDeliversEditedBodyOnce(t *testing.T) {
	t.Parallel()
	store, server, executor, q := restartFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := server.startPending(ctx, q); err != nil {
		t.Fatal(err)
	}
	cancel()
	edited, err := store.EditQueued(t.Context(), "workspace", "restart", q.TurnID, "edited while paused", 1)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err = server.startPending(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	detail, err := store.Detail(t.Context(), "workspace", "restart")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ControlQueue(t.Context(), "workspace", "restart", api.QueueControl{Action: "resume", ExpectedQueueRevision: detail.Queue.Revision}); err != nil {
		t.Fatal(err)
	}
	select {
	case delivered := <-executor.delivered:
		if delivered.Prompt != edited.Text {
			t.Fatal("old queued body delivered", delivered.Prompt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("HTTP cancellation killed queued execution")
	}
	server.Close()
	if executor.calls.Load() != 1 {
		t.Fatal("retry launched duplicate native execution")
	}
}
func TestShutdownLeavesUnstartedQueuePendingForExplicitRecovery(t *testing.T) {
	t.Parallel()
	store, server, executor, q := restartFixture(t)
	if _, err := server.startPending(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	server.Close()
	detail, err := store.Detail(t.Context(), "workspace", "restart")
	if err != nil || detail.Turns[0].Status != "queued" || executor.calls.Load() != 0 {
		t.Fatal("unstarted prompt lost on shutdown", detail, err)
	}
	q.Native.RuntimeGeneration = 8
	if _, err = server.startPending(t.Context(), q); err == nil {
		t.Fatal("different runtime generation accepted")
	}
}
