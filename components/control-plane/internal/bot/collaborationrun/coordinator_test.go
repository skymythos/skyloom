package collaborationrun

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func coordinatorFixture(t *testing.T) (*harness, Root, CoordinatorActivation) {
	t.Helper()
	h := newHarness(t)
	var err error
	h.svc, err = New(Config{Repository: h.repo, Authority: h.auth, Targets: h.targets, Checker: h.checker, BudgetMode: BudgetNone, ProofMaxAge: time.Minute, LeaseTTL: testLease, Owner: "coordinator-test"})
	if err != nil {
		t.Fatal(err)
	}
	root := h.openRootIn("without-policy", "conv-coordinator", "human", "sess-a")
	a := CoordinatorActivation{ID: "initial-coordinator", RootID: root.ID, SessionID: "coordinator-session", InvocationID: "initial-invocation", Target: ExecutionTarget{Kind: TargetPersonalMachine, ID: "machine-original", Generation: 3}, State: "running"}
	if err = h.repo.BindCoordinator(h.ctx, a); err != nil {
		t.Fatal(err)
	}
	return h, root, a
}
func coordinatorPermit(t *testing.T, h *harness, root Root, initial CoordinatorActivation) ContinuationPermit {
	t.Helper()
	d := h.dispatch(root, "child-result", "sess-a")
	if _, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "completed-child", Usage{})); err != nil {
		t.Fatal(err)
	}
	if err := h.repo.CompleteCoordinator(h.ctx, initial.ID); err != nil {
		t.Fatal(err)
	}
	ticket, err := h.svc.RegisterContinuation(h.ctx, h.principal, root.ID, "coordinator-batch", []string{d.ID})
	if err != nil {
		t.Fatal(err)
	}
	permit, err := h.repo.ContinuationPermit(h.ctx, ticket.Continuation.ID, ticket.Continuation.Fence)
	if err != nil {
		t.Fatal(err)
	}
	return permit
}
func TestCoordinatorContinuationAcceptedOnceAndNeverRestarted(t *testing.T) {
	h, root, initial := coordinatorFixture(t)
	permit := coordinatorPermit(t, h, root, initial)
	var wg sync.WaitGroup
	errorsCh := make(chan error, 8)
	ids := make(chan string, 8)
	for range 8 {
		wg.Go(func() { v, err := h.repo.EnqueueCoordinator(h.ctx, permit); errorsCh <- err; ids <- v.ID })
	}
	wg.Wait()
	close(errorsCh)
	close(ids)
	for err := range errorsCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	var id string
	for v := range ids {
		if id != "" && id != v {
			t.Fatal("duplicate coordinator activation")
		}
		id = v
	}
	if n := h.count(`SELECT count(*) FROM collaboration_coordinator_activations`); n != 2 {
		t.Fatalf("activations=%d", n)
	}
	a, err := h.repo.BeginCoordinator(h.ctx, id)
	if err != nil || a.Target != initial.Target || a.SessionID != initial.SessionID {
		t.Fatalf("original identity lost: %+v %v", a, err)
	}
	if _, err = h.repo.BeginCoordinator(h.ctx, id); !errors.Is(err, ErrAlreadyDispatched) {
		t.Fatalf("ambiguous Start replayed: %v", err)
	}
	if _, err = h.repo.FinishRoot(h.ctx, root.ID, RootCompleted); !errors.Is(err, ErrConflict) {
		t.Fatalf("active coordinator finished root: %v", err)
	}
	if err = h.repo.ConfirmContinuation(h.ctx, permit.ID, permit.Fence, a.InvocationID); err != nil {
		t.Fatal(err)
	}
	if err = h.repo.CompleteCoordinator(h.ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err = h.repo.FinishRoot(h.ctx, root.ID, RootCompleted); err != nil {
		t.Fatal(err)
	}
}
func TestCoordinatorCancellationWaitsForRealParentExit(t *testing.T) {
	h, root, initial := coordinatorFixture(t)
	stopped, _, err := h.repo.RequestStop(h.ctx, root.ID, StopCancel, "user cancel")
	if err != nil || stopped.State != RootCancelling {
		t.Fatalf("parent exit fabricated: %+v %v", stopped, err)
	}
	if err = h.repo.CompleteCoordinator(h.ctx, initial.ID); err != nil {
		t.Fatal(err)
	}
	stopped, err = h.repo.GetRoot(h.ctx, root.ID)
	if err != nil || stopped.State != RootCancelled {
		t.Fatalf("drain: %+v %v", stopped, err)
	}
}
func TestCoordinatorStopBetweenPermitAndAcceptanceRejectsLateContinuation(t *testing.T) {
	h, root, initial := coordinatorFixture(t)
	permit := coordinatorPermit(t, h, root, initial)
	if _, _, err := h.repo.RequestStop(h.ctx, root.ID, StopCancel, "stop before accept"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.EnqueueCoordinator(h.ctx, permit); !errors.Is(err, ErrRootNotActive) {
		t.Fatalf("late continuation accepted: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_coordinator_activations`); n != 1 {
		t.Fatal("late activation created")
	}
}
func TestCoordinatorQueuedStopDoesNotStartOrPretendRemoteExit(t *testing.T) {
	h, root, initial := coordinatorFixture(t)
	permit := coordinatorPermit(t, h, root, initial)
	next, err := h.repo.EnqueueCoordinator(h.ctx, permit)
	if err != nil {
		t.Fatal(err)
	}
	stopped, _, err := h.repo.RequestStop(h.ctx, root.ID, StopCancel, "stop queued")
	if err != nil || stopped.State != RootCancelling {
		t.Fatalf("stop: %+v %v", stopped, err)
	}
	if _, err = h.repo.BeginCoordinator(h.ctx, next.ID); !errors.Is(err, ErrRootNotActive) {
		t.Fatalf("queued Start after cancel: %v", err)
	}
	if err = h.repo.SuppressCoordinator(h.ctx, next.ID); err != nil {
		t.Fatal(err)
	}
	stopped, err = h.repo.GetRoot(h.ctx, root.ID)
	if err != nil || stopped.State != RootCancelled {
		t.Fatalf("queued drain: %+v %v", stopped, err)
	}
}
