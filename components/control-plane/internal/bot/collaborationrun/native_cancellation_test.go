package collaborationrun

import (
	"context"
	"errors"
	"testing"
)

func TestCancelUnacceptedNativeContinuationFencesLateAdmissionAndFinishesRoot(t *testing.T) {
	h, root, activation, permit := nativeObsoleteFixture(t)
	ids, err := h.repo.NativeContinuationReceiptIDs(h.ctx, root.ID, permit.ID)
	if err != nil || len(ids) != 1 || ids[0] != "attention" {
		t.Fatalf("registered receipt identities lost: %v %v", ids, err)
	}
	if _, err = h.repo.NativeContinuationReceiptIDs(h.ctx, "foreign-root", permit.ID); !errors.Is(err, ErrExecutionUnverifiable) {
		t.Fatalf("foreign Root read its receipt capability: %v", err)
	}
	if _, _, err = h.repo.RequestStop(h.ctx, root.ID, StopCancel, "owner"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = h.repo.CancelUnacceptedNativeContinuation(h.ctx, activation); err != nil {
			t.Fatal(err)
		}
	}
	current := h.root(root.ID)
	if current.State != RootCancelled || current.ActiveCount != 0 {
		t.Fatalf("stopped Root retained the unaccepted coordinator: %+v", current)
	}
	continuation, err := h.repo.GetContinuation(h.ctx, permit.ID)
	if err != nil || continuation.State != ContinuationSuppressed || continuation.Fence != permit.Fence+1 {
		t.Fatalf("cancelled admission retained its fence: %+v %v", continuation, err)
	}
	if _, err = h.repo.EnqueueCoordinator(h.ctx, permit); err == nil {
		t.Fatal("late submit reopened the cancelled Root")
	}
}

func TestCancelUnacceptedNativeContinuationRejectsUnprovenOrChangedExecution(t *testing.T) {
	for _, scenario := range []string{"active", "target", "turn", "batch", "submitted"} {
		t.Run(scenario, func(t *testing.T) {
			h, root, activation, permit := nativeObsoleteFixture(t)
			if scenario == "submitted" {
				if err := h.repo.ConfirmContinuation(h.ctx, permit.ID, permit.Fence, "accepted-invocation"); err != nil {
					t.Fatal(err)
				}
			}
			if scenario != "active" {
				if _, _, err := h.repo.RequestStop(h.ctx, root.ID, StopCancel, "owner"); err != nil {
					t.Fatal(err)
				}
			}
			expected := activation
			switch scenario {
			case "target":
				expected.Target.Generation++
			case "turn":
				expected.NativeTurnID = "different-turn"
			case "batch":
				expected.ContinuationID = "different-batch"
			}
			if err := h.repo.CancelUnacceptedNativeContinuation(h.ctx, expected); err == nil {
				t.Fatal("unproven coordinator cancellation released its obligation")
			}
			got, err := h.repo.Coordinator(h.ctx, root.ID)
			if err != nil || got.State != activation.State || got.Target != activation.Target {
				t.Fatalf("rejected cancellation changed coordinator: %+v %v", got, err)
			}
		})
	}
}

func TestCancelUnacceptedNativeContinuationRejectsUnregisteredActivation(t *testing.T) {
	for _, scenario := range []string{"unknown-root", "unknown-activation", "original-main"} {
		t.Run(scenario, func(t *testing.T) {
			h, root, activation, permit := nativeObsoleteFixture(t)
			if _, _, err := h.repo.RequestStop(h.ctx, root.ID, StopCancel, "owner"); err != nil {
				t.Fatal(err)
			}
			before, err := h.repo.GetContinuation(h.ctx, permit.ID)
			if err != nil {
				t.Fatal(err)
			}
			expected := activation
			switch scenario {
			case "unknown-root":
				expected.RootID = "unregistered-root"
			case "unknown-activation":
				expected.ID = "unregistered-activation"
			case "original-main":
				expected.ID = "native-initial"
			}
			if err := h.repo.CancelUnacceptedNativeContinuation(h.ctx, expected); err == nil {
				t.Fatal("unregistered cancellation released obligation")
			}
			current, err := h.repo.Coordinator(h.ctx, root.ID)
			if err != nil || current.State != activation.State || current.ID != activation.ID {
				t.Fatalf("refusal changed registered coordinator: %+v %v", current, err)
			}
			continuation, err := h.repo.GetContinuation(h.ctx, permit.ID)
			if err != nil || continuation.State != before.State || continuation.Fence != before.Fence || h.root(root.ID).State != RootCancelling {
				t.Fatalf("refusal revoked durable authority: %+v %v", continuation, err)
			}
		})
	}
}

func TestNativeContinuationReceiptLookupCancellationRetainsObligation(t *testing.T) {
	h, root, activation, permit := nativeObsoleteFixture(t)
	ctx, cancel := context.WithCancel(h.ctx)
	cancel()
	if _, err := h.repo.NativeContinuationReceiptIDs(ctx, root.ID, permit.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled lookup=%v", err)
	}
	ids, err := h.repo.NativeContinuationReceiptIDs(h.ctx, root.ID, permit.ID)
	if err != nil || len(ids) != 1 || ids[0] != "attention" {
		t.Fatalf("cancelled query lost registered receipts: %v %v", ids, err)
	}
	current, err := h.repo.Coordinator(h.ctx, root.ID)
	if err != nil || current.State != activation.State || h.root(root.ID).State != RootActive {
		t.Fatalf("cancelled lookup changed obligation: %+v %v", current, err)
	}
}
