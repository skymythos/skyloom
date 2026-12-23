package collaborationrun

import (
	"errors"
	"testing"
	"time"
)

func threadReceipt(id, source string) []ThreadContinuationReceipt {
	return []ThreadContinuationReceipt{{ReceiptID: id, SourceTurnID: source}}
}

func TestThreadContinuationSharesPermitLeaseAndSurvivesMigration(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("thread-main", "human-thread")
	receipts := threadReceipt("thread-receipt", root.SourceTurnID)
	ticket, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "thread-batch", receipts)
	if err != nil || !ticket.Claimed || len(ticket.Continuation.DelegationIDs) != 0 {
		t.Fatalf("thread ticket=%+v %v", ticket, err)
	}
	if _, err = h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "thread-batch", receipts); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("live lease replay: %v", err)
	}
	if err = h.repo.Migrate(h.ctx); err != nil {
		t.Fatal(err)
	}
	if count := h.count(`SELECT count(*) FROM collaboration_thread_continuation_receipts`); count != 1 {
		t.Fatalf("migration lost receipt: %d", count)
	}
	reopened, err := NewPostgresRepositoryWithClock(h.pool, h.clock)
	if err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(2 * testLease)
	ticket, err = reopened.RegisterContinuation(h.ctx, RegisterContinuationInput{ID: "thread-batch", RootID: root.ID, ThreadReceipts: receipts, Owner: "restarted", LeaseTTL: testLease})
	if err != nil || !ticket.Claimed || ticket.Continuation.Fence != 2 {
		t.Fatalf("recovery=%+v %v", ticket, err)
	}
	permit, err := reopened.ContinuationPermit(h.ctx, ticket.Continuation.ID, ticket.Continuation.Fence)
	if err != nil || permit.RootID != root.ID {
		t.Fatalf("permit=%+v %v", permit, err)
	}
	if err = reopened.ConfirmContinuation(h.ctx, permit.ID, permit.Fence, "main-next-turn"); err != nil {
		t.Fatal(err)
	}
	ticket, err = h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "thread-batch", receipts)
	if err != nil || ticket.Claimed || ticket.Continuation.State != ContinuationSubmitted {
		t.Fatalf("submitted replay=%+v %v", ticket, err)
	}
	if got := h.root(root.ID); got.ContinuationCount != 1 {
		t.Fatalf("count=%d", got.ContinuationCount)
	}
}

func TestThreadContinuationReceiptIsConsumedOnceAndBoundToSourceRoot(t *testing.T) {
	h := newHarness(t)
	one := h.openRoot("thread-main", "human-one")
	two := h.openRoot("other-thread-main", "human-two")
	if _, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, one.ID, "foreign-source", threadReceipt("foreign", two.SourceTurnID)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-root source: %v", err)
	}
	if _, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, one.ID, "one", threadReceipt("same-receipt", one.SourceTurnID)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, one.ID, "two", threadReceipt("same-receipt", one.SourceTurnID)); !errors.Is(err, ErrAlreadyConsumed) {
		t.Fatalf("receipt consumed twice: %v", err)
	}
	if _, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, two.ID, "three", threadReceipt("same-receipt", two.SourceTurnID)); !errors.Is(err, ErrAlreadyConsumed) {
		t.Fatalf("cross-root receipt reuse: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_continuations`); n != 1 {
		t.Fatalf("failed admission left rows: %d", n)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_continuation_items`); n != 0 {
		t.Fatal("thread receipt fabricated a delegation")
	}
	if _, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, one.ID, "one", threadReceipt("same-receipt", two.SourceTurnID)); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed source replay: %v", err)
	}
}

func TestThreadContinuationPausedStoppedAndExpiredRootsStayFenced(t *testing.T) {
	for _, control := range []string{"paused", "stopped", "expired"} {
		t.Run(control, func(t *testing.T) {
			h := newHarness(t)
			root := h.openRoot("thread-main", "human")
			var err error
			switch control {
			case "paused":
				_, err = h.repo.SetPaused(h.ctx, root.ID, h.principal.SubjectID, root.Revision, true)
			case "stopped":
				_, _, err = h.repo.RequestStop(h.ctx, root.ID, StopCancel, "owner")
			case "expired":
				h.clock.Advance(11 * time.Minute)
			}
			if err != nil {
				t.Fatal(err)
			}
			found, err := h.repo.ThreadSourceRoot(h.ctx, root.OwnerUserID, root.WorkspaceID, root.ConversationID, root.SourceTurnID)
			if err != nil || found.ID != root.ID {
				t.Fatalf("source vanished after %s: %+v %v", control, found, err)
			}
			_, err = h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "blocked", threadReceipt("receipt", root.SourceTurnID))
			if !errors.Is(err, ErrRootNotActive) && !errors.Is(err, ErrDeadlineExceeded) {
				t.Fatalf("%s admitted: %v", control, err)
			}
			if n := h.count(`SELECT count(*) FROM collaboration_continuations`); n != 0 {
				t.Fatal("blocked root created continuation")
			}
		})
	}
}

func TestThreadContinuationUsesSharedContinuationBudget(t *testing.T) {
	h := newHarness(t)
	limits := testLimits()
	limits.MaxContinuations = 1
	h.setPolicy("ws-1", limits, true)
	root := h.openRoot("thread-main", "human")
	if _, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "first", threadReceipt("first-receipt", root.SourceTurnID)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "second", threadReceipt("second-receipt", root.SourceTurnID)); !errors.Is(err, ErrContinuationLimit) {
		t.Fatalf("budget bypassed: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_thread_continuation_receipts`); n != 1 {
		t.Fatalf("over-budget receipt recorded: %d", n)
	}
}

func TestThreadContinuationAcceptsOnlySameRootNativeCoordinatorSources(t *testing.T) {
	h := newHarness(t)
	root := h.openFusion("thread-main", "human")
	activation := CoordinatorActivation{ID: "native-main", RootID: root.ID, SessionID: root.CoordinatorSessionID, InvocationID: "native-source", NativeTurnID: "native-follow-up", Target: ExecutionTarget{Kind: TargetDevelopmentEnvironment, ID: "env", Generation: 1}}
	if err := h.repo.BindNativeCoordinator(h.ctx, activation); err != nil {
		t.Fatal(err)
	}
	found, err := h.repo.ThreadSourceRoot(h.ctx, root.OwnerUserID, root.WorkspaceID, root.ConversationID, activation.NativeTurnID)
	if err != nil || found.ID != root.ID {
		t.Fatalf("native source=%+v %v", found, err)
	}
	if _, err = h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "native-batch", threadReceipt("native-receipt", activation.NativeTurnID)); err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{"other-owner", ""} {
		if _, err = h.repo.ThreadSourceRoot(h.ctx, owner, root.WorkspaceID, root.ConversationID, activation.NativeTurnID); err == nil {
			t.Fatal("foreign source owner admitted")
		}
	}
	if _, err = h.repo.ThreadSourceRoot(h.ctx, root.OwnerUserID, root.WorkspaceID, "other-main", activation.NativeTurnID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-conversation source: %v", err)
	}
}

func TestThreadContinuationRejectsInvalidAndMixedRegistration(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("thread-main", "human")
	for _, receipts := range [][]ThreadContinuationReceipt{nil, {{ReceiptID: "r", SourceTurnID: ""}}, {{ReceiptID: "r", SourceTurnID: "s"}, {ReceiptID: "r", SourceTurnID: "s"}}} {
		if _, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "bad", receipts); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid receipt input: %v", err)
		}
	}
	d := h.dispatch(root, "member", "sess-a")
	if _, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "done", Usage{})); err != nil {
		t.Fatal(err)
	}
	_, err := h.repo.RegisterContinuation(h.ctx, RegisterContinuationInput{ID: "mixed", RootID: root.ID, DelegationIDs: []string{d.ID}, ThreadReceipts: threadReceipt("receipt", root.SourceTurnID), Owner: "test", LeaseTTL: testLease})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("mixed member/thread registration: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_continuation_items`); n != 0 {
		t.Fatal("mixed batch consumed member result")
	}
}
