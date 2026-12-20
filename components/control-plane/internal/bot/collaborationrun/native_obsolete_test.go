package collaborationrun

import (
	"errors"
	"testing"
	"time"
)

func nativeObsoleteFixture(t *testing.T) (*harness, Root, CoordinatorActivation, ContinuationPermit) {
	t.Helper()
	h := newHarness(t)
	root := h.openFusion("native-obsolete", "human")
	initial := CoordinatorActivation{ID: "native-initial", RootID: root.ID, SessionID: root.CoordinatorSessionID, InvocationID: "native-initial", NativeTurnID: root.SourceTurnID, Target: ExecutionTarget{Kind: TargetDevelopmentEnvironment, ID: "env", Generation: 1}}
	if err := h.repo.BindNativeCoordinator(h.ctx, initial); err != nil {
		t.Fatal(err)
	}
	if err := h.repo.CompleteCoordinator(h.ctx, initial.ID); err != nil {
		t.Fatal(err)
	}
	ticket, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "obsolete-batch", threadReceipt("attention", root.SourceTurnID))
	if err != nil {
		t.Fatal(err)
	}
	permit, err := h.repo.ContinuationPermit(h.ctx, ticket.Continuation.ID, ticket.Continuation.Fence)
	if err != nil {
		t.Fatal(err)
	}
	a, err := h.repo.EnqueueCoordinator(h.ctx, permit)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.repo.BindNativeContinuation(h.ctx, a.ID, "never-accepted-turn"); err != nil {
		t.Fatal(err)
	}
	a, err = h.repo.BeginCoordinator(h.ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return h, root, a, permit
}

// 未启动续轮按原身份幂等收敛并撤销旧fence；原工作保持活跃，允许真实结果创建下一轮。
func TestSuppressUnacceptedNativeContinuationKeepsRootAndFencesReplay(t *testing.T) {
	h, root, a, permit := nativeObsoleteFixture(t)
	for range 2 {
		if err := h.repo.SuppressUnacceptedNativeContinuation(h.ctx, a, permit.Fence); err != nil {
			t.Fatal(err)
		}
	}
	activation, err := h.repo.Coordinator(h.ctx, root.ID)
	if err != nil || activation.State != "terminal" || activation.NativeTurnID != a.NativeTurnID {
		t.Fatalf("activation=%+v error=%v", activation, err)
	}
	continuation, err := h.repo.GetContinuation(h.ctx, permit.ID)
	if err != nil || continuation.State != ContinuationSuppressed || continuation.Fence != permit.Fence+1 || continuation.TurnRef != "" {
		t.Fatalf("continuation=%+v error=%v", continuation, err)
	}
	if got := h.root(root.ID); got.State != RootActive {
		t.Fatalf("obsolete signal ended root=%+v", got)
	}
	if err = h.repo.ConfirmContinuation(h.ctx, permit.ID, permit.Fence, "late-turn"); !errors.Is(err, ErrFenceMismatch) {
		t.Fatalf("late confirm passed=%v", err)
	}
	if _, err = h.repo.EnqueueCoordinator(h.ctx, permit); !errors.Is(err, ErrFenceMismatch) {
		t.Fatalf("late enqueue passed=%v", err)
	}
	next, err := h.svc.RegisterThreadContinuation(h.ctx, h.principal, root.ID, "real-result-batch", threadReceipt("completion", root.SourceTurnID))
	if err != nil {
		t.Fatal(err)
	}
	nextPermit, err := h.repo.ContinuationPermit(h.ctx, next.Continuation.ID, next.Continuation.Fence)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.repo.EnqueueCoordinator(h.ctx, nextPermit); err != nil {
		t.Fatalf("next result blocked=%v", err)
	}
}

func TestSuppressUnacceptedNativeContinuationRejectsChangedAuthorityAndIdentity(t *testing.T) {
	for _, scenario := range []string{"fence", "native-turn", "target", "submitted", "paused", "stopped", "expired-lease", "invalid"} {
		t.Run(scenario, func(t *testing.T) {
			h, root, a, permit := nativeObsoleteFixture(t)
			expected := a
			fence := permit.Fence
			want := ErrFenceMismatch
			var err error
			switch scenario {
			case "fence":
				fence++
			case "native-turn":
				expected.NativeTurnID, want = "foreign", ErrIdempotencyConflict
			case "target":
				expected.Target.ID, want = "foreign", ErrIdempotencyConflict
			case "submitted":
				err = h.repo.ConfirmContinuation(h.ctx, permit.ID, permit.Fence, a.InvocationID)
			case "paused":
				_, err = h.repo.SetPaused(h.ctx, root.ID, h.principal.SubjectID, h.root(root.ID).Revision, true)
				want = ErrRootNotActive
			case "stopped":
				_, _, err = h.repo.RequestStop(h.ctx, root.ID, StopCancel, "owner")
				want = ErrRootNotActive
			case "expired-lease":
				h.clock.Advance(testLease + time.Second)
				want = ErrLeaseExpired
			case "invalid":
				expected.NativeTurnID, want = "", ErrInvalid
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = h.repo.SuppressUnacceptedNativeContinuation(h.ctx, expected, fence); !errors.Is(err, want) {
				t.Fatalf("%s: error=%v want=%v", scenario, err, want)
			}
			current, err := h.repo.Coordinator(h.ctx, root.ID)
			if err != nil || current.State != "dispatching" {
				t.Fatalf("refusal modified activation=%+v error=%v", current, err)
			}
		})
	}
}

// 进程重启后由新租约重新领取原意图；旧fence不能收敛新领取者，新领取者可以安全撤销失效批次。
func TestSuppressUnacceptedNativeContinuationRecoversExpiredLease(t *testing.T) {
	h, root, a, permit := nativeObsoleteFixture(t)
	h.clock.Advance(testLease + time.Second)
	reopened, err := NewPostgresRepositoryWithClock(h.pool, h.clock)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := reopened.RegisterContinuation(h.ctx, RegisterContinuationInput{ID: permit.ID, RootID: root.ID, ThreadReceipts: threadReceipt("attention", root.SourceTurnID), Owner: "restarted", LeaseTTL: testLease})
	if err != nil || !ticket.Claimed || ticket.Continuation.Fence != permit.Fence+1 {
		t.Fatalf("recovery claim=%+v error=%v", ticket, err)
	}
	if err = h.repo.SuppressUnacceptedNativeContinuation(h.ctx, a, permit.Fence); !errors.Is(err, ErrFenceMismatch) {
		t.Fatalf("old claimant suppressed new intent=%v", err)
	}
	if err = reopened.SuppressUnacceptedNativeContinuation(h.ctx, a, ticket.Continuation.Fence); err != nil {
		t.Fatalf("new claimant could not settle obsolete intent=%v", err)
	}
	current, err := reopened.GetContinuation(h.ctx, permit.ID)
	if err != nil || current.State != ContinuationSuppressed || current.Fence != ticket.Continuation.Fence+1 {
		t.Fatalf("recovered continuation=%+v error=%v", current, err)
	}
}
