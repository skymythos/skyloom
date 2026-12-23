package collaborationrun

import (
	"errors"
	"testing"
	"time"
)

func idleNativeRootFixture(t *testing.T) (*harness, Root) {
	t.Helper()
	h := newHarness(t)
	var err error
	h.svc, err = New(Config{Repository: h.repo, Authority: h.auth, Targets: h.targets, Checker: h.checker, BudgetMode: BudgetNone, ProofMaxAge: time.Minute, LeaseTTL: testLease, Owner: "idle-native-test"})
	if err != nil {
		t.Fatal(err)
	}
	root := h.openFusion("idle-native", "human")
	initial := CoordinatorActivation{ID: "idle-coordinator", RootID: root.ID, SessionID: root.CoordinatorSessionID, InvocationID: "idle-coordinator", NativeTurnID: root.SourceTurnID, Target: ExecutionTarget{Kind: TargetDevelopmentEnvironment, ID: "env", Generation: 1}}
	if err := h.repo.BindNativeCoordinator(h.ctx, initial); err != nil {
		t.Fatal(err)
	}
	if err := h.repo.CompleteCoordinator(h.ctx, initial.ID); err != nil {
		t.Fatal(err)
	}
	return h, h.root(root.ID)
}
func TestCancelIdleNativeRootClosesWithoutDeliveryAndIsIdempotent(t *testing.T) {
	h, root := idleNativeRootFixture(t)
	if err := h.repo.CancelIdleNativeRoot(h.ctx, root); err != nil {
		t.Fatal(err)
	}
	stopped := h.root(root.ID)
	if stopped.State != RootCancelled || stopped.ActiveCount != 0 || stopped.StopKind != StopCancel {
		t.Fatal(stopped)
	}
	if err := h.repo.CancelIdleNativeRoot(h.ctx, stopped); err != nil {
		t.Fatal(err)
	}
	if current := h.root(root.ID); current.Revision != stopped.Revision {
		t.Fatalf("idempotent close changed revision: %+v", current)
	}
	if _, err := h.repo.CurrentDelivery(h.ctx, root.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stop invented delivery: %v", err)
	}
}
func TestCancelIdleNativeRootPreservesConcurrentAndPendingObligations(t *testing.T) {
	for _, scenario := range []string{"stale-revision", "pending-continuation", "accepted-thread", "terminal-thread-awaiting-receipt"} {
		t.Run(scenario, func(t *testing.T) {
			h, root := idleNativeRootFixture(t)
			expected := root
			switch scenario {
			case "stale-revision":
				expected.Revision--
			case "pending-continuation":
				if _, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "idle-batch", threadReceipt("idle-receipt", root.SourceTurnID)); err != nil {
					t.Fatal(err)
				}
				expected = h.root(root.ID)
			case "accepted-thread", "terminal-thread-awaiting-receipt":
				execution, err := h.repo.RegisterThreadExecution(h.ctx, ThreadExecution{ID: "idle-child", RootID: root.ID, OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID, ParentConversationID: root.ConversationID, SourceTurnID: root.SourceTurnID, ConversationID: "child", TurnID: "child-turn", StartKey: "idle-child", RequestDigest: digestOf("idle-child"), Target: ExecutionTarget{Kind: TargetDevelopmentEnvironment, ID: "env", Generation: 1}})
				if err != nil {
					t.Fatal(err)
				}
				if execution, err = h.repo.MarkThreadExecution(h.ctx, execution.ID, execution.Revision, ThreadAccepted); err != nil {
					t.Fatal(err)
				}
				if scenario == "terminal-thread-awaiting-receipt" {
					if err = h.repo.CompleteThreadExecution(h.ctx, execution.ID, execution.Revision, "succeeded", []byte("[]")); err != nil {
						t.Fatal(err)
					}
				}
				expected = h.root(root.ID)
			}
			before := h.root(root.ID)
			if err := h.repo.CancelIdleNativeRoot(h.ctx, expected); err != nil {
				t.Fatal(err)
			}
			after := h.root(root.ID)
			if after.State != RootActive || after.Revision != before.Revision || after.ActiveCount != before.ActiveCount {
				t.Fatalf("idle close changed live obligation: %+v", after)
			}
		})
	}
}
func TestCancelIdleNativeRootMissingIdentityCannotAffectExistingRoot(t *testing.T) {
	h, root := idleNativeRootFixture(t)
	if err := h.repo.CancelIdleNativeRoot(h.ctx, Root{ID: "missing-root"}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if current := h.root(root.ID); current.State != RootActive || current.Revision != root.Revision {
		t.Fatal(current)
	}
}
