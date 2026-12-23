package collaborationrun

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type starterFunc func(context.Context, identity.Principal, DispatchExecution) (ExecutionObservation, error)

func (f starterFunc) StartDelegation(ctx context.Context, p identity.Principal, in DispatchExecution) (ExecutionObservation, error) {
	return f(ctx, p, in)
}

func TestDispatchConcurrentReplayStartsOriginalExecutionOnce(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("dispatch-once", "turn-1")
	q := DispatchRequest{RootID: root.ID, DelegationID: "dispatch-once", CoordinatorID: root.CoordinatorID, TargetSessionID: "sess-a", Instruction: "检查当前变更"}
	var calls atomic.Int32
	start := starterFunc(func(ctx context.Context, p identity.Principal, in DispatchExecution) (ExecutionObservation, error) {
		calls.Add(1)
		if in.Root.ID != root.ID || in.Root.SourceTurnID != root.SourceTurnID || in.Delegation.Execution.ID != "env-sess-a" || in.Instruction != q.Instruction || p.SubjectID != root.OwnerUserID {
			t.Error("frozen dispatch identity lost")
		}
		return ExecutionObservation{Phase: PhaseRunning, ExecutionID: "execution-one"}, nil
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, err := h.svc.Dispatch(h.ctx, h.principal, q, start)
			if err != nil {
				t.Errorf("dispatch: %v", err)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("Start called %d times", calls.Load())
	}
	d := h.delegation(q.DelegationID)
	if d.State != DelegationAccepted || d.ExecutionID != "execution-one" || !d.SlotHeld {
		t.Fatalf("receipt: %+v", d)
	}
	q.Instruction = "another task"
	if _, err := h.svc.Dispatch(h.ctx, h.principal, q, start); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed replay: %v", err)
	}
}

func TestDispatchCancelledRequestPersistsUnknownWithoutAnotherStart(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("dispatch-unknown", "turn-1")
	q := DispatchRequest{RootID: root.ID, DelegationID: "dispatch-unknown", CoordinatorID: root.CoordinatorID, TargetSessionID: "sess-a", Instruction: "检查"}
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	var calls int
	start := starterFunc(func(context.Context, identity.Principal, DispatchExecution) (ExecutionObservation, error) {
		calls++
		cancel()
		return ExecutionObservation{}, context.Canceled
	})
	d, err := h.svc.Dispatch(ctx, h.principal, q, start)
	if !errors.Is(err, context.Canceled) || d.State != DelegationUnknown || !d.SlotHeld {
		t.Fatalf("unknown: %+v %v", d, err)
	}
	if _, err = h.svc.Dispatch(h.ctx, h.principal, q, start); err != nil || calls != 1 {
		t.Fatalf("unknown replay: calls=%d err=%v", calls, err)
	}
}

func TestDispatchDoesNotTreatInvalidReceiptAsCompletion(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("dispatch-receipt", "turn-1")
	q := DispatchRequest{RootID: root.ID, DelegationID: "dispatch-receipt", CoordinatorID: root.CoordinatorID, TargetSessionID: "sess-a", Instruction: "检查"}
	d, err := h.svc.Dispatch(h.ctx, h.principal, q, starterFunc(func(context.Context, identity.Principal, DispatchExecution) (ExecutionObservation, error) {
		return ExecutionObservation{Phase: PhaseTerminal, ExecutionID: "one", Terminal: &TerminalEvidence{ExecutionID: "other", CompletionID: "completion", State: DelegationSucceeded}}, nil
	}))
	if !errors.Is(err, ErrExecutionUnverifiable) || d.State != DelegationUnknown || !d.SlotHeld {
		t.Fatalf("invalid receipt released slot: %+v %v", d, err)
	}
}
