package agentconversation

import (
	"context"
	"errors"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type admissionBarrierExecutor struct {
	waiting chan struct{}
	permit  chan struct{}
	started chan native.RunRequest
	finish  chan struct{}
}

func (*admissionBarrierExecutor) Run(context.Context, native.RunRequest, func(native.Event) error) error {
	return errors.New("legacy Run called")
}

func (e *admissionBarrierExecutor) RunWithAdmission(ctx context.Context, _ native.RunRequest, admit func() (native.RunRequest, error), emit func(native.Event) error) error {
	close(e.waiting)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-e.permit:
	}
	request, err := admit()
	if err != nil {
		return err
	}
	e.started <- request
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-e.finish:
	}
	return emit(native.Event{Sequence: 1, Kind: "completed", Text: "done"})
}

func (*admissionBarrierExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

func TestTurnStaysQueuedUntilNativeAdmissionAndRefreshesActionMode(t *testing.T) {
	t.Parallel()
	executor := &admissionBarrierExecutor{waiting: make(chan struct{}), permit: make(chan struct{}), started: make(chan native.RunRequest, 1), finish: make(chan struct{})}
	fixture := openProjectGRPCFixture(t, executor)
	t.Cleanup(func() {
		select {
		case <-executor.permit:
		default:
			close(executor.permit)
		}
		select {
		case <-executor.finish:
		default:
			close(executor.finish)
		}
	})
	conversation := grpcPrepareConversation(t, fixture, "", "admission-conversation")
	grpcAcceptTurn(t, fixture, conversation, "admission-turn")
	select {
	case <-executor.waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("executor did not wait for capacity")
	}
	queued := waitProjectTurn(t, fixture.store, conversation.ID, "admission-turn", "queued")
	if queued.ExecutionStopped || queued.CompletedAt != nil {
		t.Fatalf("queued turn became terminal: %+v", queued)
	}
	if _, err := fixture.store.ActionMode(t.Context(), "workspace", conversation.ID, "confirm_each", conversation.ActionModeRevision); err != nil {
		t.Fatal(err)
	}
	close(executor.permit)
	select {
	case request := <-executor.started:
		if request.ActionMode != "confirm_each" {
			t.Fatalf("stale action mode after capacity admission: %s", request.ActionMode)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("turn did not enter executor after admission")
	}
	waitProjectTurn(t, fixture.store, conversation.ID, "admission-turn", "running")
	close(executor.finish)
	waitProjectTurn(t, fixture.store, conversation.ID, "admission-turn", "succeeded")
}
