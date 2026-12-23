package agentconversation

import (
	"context"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type admittedContextKey struct{}
type lifetimeExecutor struct{ started chan context.Context }

func (e *lifetimeExecutor) Run(ctx context.Context, _ native.RunRequest, _ func(native.Event) error) error {
	e.started <- ctx
	<-ctx.Done()
	return ctx.Err()
}
func (*lifetimeExecutor) Permission(context.Context, native.PermissionResponse) error { return nil }

func TestAdmittedQueueRetainsRequestValuesAndStopsWithServer(t *testing.T) {
	t.Parallel()
	store, server, _, request := restartFixture(t)
	executor := &lifetimeExecutor{started: make(chan context.Context, 1)}
	server.executor = executor
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), admittedContextKey{}, "request-owner"), 20*time.Millisecond)
	defer cancel()
	if _, err := server.startPending(ctx, request); err != nil {
		t.Fatal(err)
	}
	cancel()
	state, err := store.Detail(t.Context(), "workspace", "restart")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ControlQueue(t.Context(), "workspace", "restart", api.QueueControl{Action: "resume", ExpectedQueueRevision: state.Queue.Revision}); err != nil {
		t.Fatal(err)
	}
	select {
	case active := <-executor.started:
		deadline, ok := active.Deadline()
		if active.Value(admittedContextKey{}) != "request-owner" || active.Err() != nil || !ok || time.Until(deadline) < time.Second {
			t.Fatalf("admitted turn inherited RPC lifetime or lost values: value=%v err=%v deadline=%v", active.Value(admittedContextKey{}), active.Err(), deadline)
		}
		server.cancel()
		select {
		case <-active.Done():
		case <-time.After(time.Second):
			t.Fatal("server cancellation did not stop admitted turn")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled RPC prevented queue delivery")
	}
	server.Close()
}
