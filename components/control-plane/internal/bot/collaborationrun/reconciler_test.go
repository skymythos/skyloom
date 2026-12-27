package collaborationrun

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const testPoll = 10 * time.Second

func (h *harness) reconciler(control ExecutionControl, submitter ContinuationSubmitter, publisher EventPublisher) *Reconciler {
	h.t.Helper()
	r, err := NewReconciler(ReconcilerConfig{
		Repository: h.repo, Control: control, Submitter: submitter, Checker: h.checker, Publisher: publisher, Owner: "recon-1",
		LeaseTTL: testLease, PollInterval: testPoll, AuthorityInterval: time.Minute, BatchSize: 50,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func (h *harness) run(r *Reconciler) Report {
	h.t.Helper()
	report, err := r.RunOnce(h.ctx)
	if err != nil {
		h.t.Fatalf("run once: %v", err)
	}
	return report
}

func observation(phase ExecutionPhase, evidence *TerminalEvidence) func(ExecutionRef) (ExecutionObservation, error) {
	return func(ref ExecutionRef) (ExecutionObservation, error) {
		return ExecutionObservation{Phase: phase, ExecutionID: "exec-" + ref.InvocationID, Terminal: evidence}, nil
	}
}

func TestReconcilerStateMatrixNeverResendsStartAndOnlyRealTerminalReleasesSlot(t *testing.T) {
	terminal := &TerminalEvidence{CompletionID: "c-term", State: DelegationSucceeded, Usage: knownUsage(200, 100)}
	cases := []struct {
		name      string
		caps      ExecutionCapabilities
		observe   func(ExecutionRef) (ExecutionObservation, error)
		wantState DelegationState
		wantSlot  bool
	}{
		{"control cannot look up", ExecutionCapabilities{}, nil, DelegationUnknown, true},
		{"lookup fails", ExecutionCapabilities{CanLookup: true}, func(ExecutionRef) (ExecutionObservation, error) { return ExecutionObservation{}, errors.New("timeout") }, DelegationUnknown, true},
		{"absent without proof of absence", ExecutionCapabilities{CanLookup: true}, observation(PhaseAbsent, nil), DelegationUnknown, true},
		{"absence capability without persistent proof", ExecutionCapabilities{CanLookup: true, AbsenceIsFinal: true}, observation(PhaseAbsent, nil), DelegationUnknown, true},
		{"absent with persistent late Start rejection", ExecutionCapabilities{CanLookup: true, AbsenceIsFinal: true}, func(ref ExecutionRef) (ExecutionObservation, error) {
			return ExecutionObservation{Phase: PhaseAbsent, Absence: &AbsenceEvidence{InvocationID: ref.InvocationID, Target: ref.Target, TombstoneID: "persistent-tombstone", NoFutureAccept: true}}, nil
		}, DelegationAbandoned, false},
		{"running", ExecutionCapabilities{CanLookup: true}, observation(PhaseRunning, nil), DelegationAccepted, true},
		{"waiting for input", ExecutionCapabilities{CanLookup: true}, observation(PhaseWaitingInput, nil), DelegationWaitingInput, true},
		{"terminal with evidence", ExecutionCapabilities{CanLookup: true}, observation(PhaseTerminal, terminal), DelegationSucceeded, false},
		{"terminal without evidence", ExecutionCapabilities{CanLookup: true}, observation(PhaseTerminal, nil), DelegationUnknown, true},
		{"terminal with a non-terminal state", ExecutionCapabilities{CanLookup: true}, observation(PhaseTerminal, &TerminalEvidence{CompletionID: "c", State: DelegationAccepted}), DelegationUnknown, true},
		{"unknown phase", ExecutionCapabilities{CanLookup: true}, observation("teleporting", nil), DelegationUnknown, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			root := h.openRoot("conv-1", "turn-1")
			d := h.dispatch(root, "inv-1", "sess-a")
			control := &fakeControl{caps: tc.caps, observe: tc.observe}
			h.clock.Advance(testLease + time.Second)
			report := h.run(h.reconciler(control, &fakeSubmitter{}, nil))
			if report.ClaimedDelegations != 1 {
				t.Fatalf("report = %+v", report)
			}
			got := h.delegation(d.ID)
			if got.State != tc.wantState || got.SlotHeld != tc.wantSlot {
				t.Fatalf("state=%s slot=%v, want %s/%v (%+v)", got.State, got.SlotHeld, tc.wantState, tc.wantSlot, got)
			}
			if got.Fence != d.Fence+1 {
				t.Fatalf("claim must bump the fence: %d -> %d", d.Fence, got.Fence)
			}
			ref := control.lookups
			if tc.caps.CanLookup && (len(ref) != 1 || ref[0].InvocationID != "inv-1" || ref[0].Target != got.Execution || ref[0].AgentID != got.TargetAgentID) {
				t.Fatalf("the original ID and original frozen target must be queried, got %+v", ref)
			}
			h.assertRootConsistent(root.ID)
			if tc.wantSlot {
				// A held slot still counts against the concurrency budget.
				if h.root(root.ID).ActiveCount != 1 {
					t.Fatalf("root = %+v", h.root(root.ID))
				}
			}
		})
	}
}

func TestReconcilerLeaseBlocksThenExpiryIsRechecked(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	d := h.dispatch(root, "inv-1", "sess-a")
	control := &fakeControl{caps: ExecutionCapabilities{CanLookup: true}, observe: observation(PhaseRunning, nil)}
	r := h.reconciler(control, &fakeSubmitter{}, nil)

	if report := h.run(r); report.ClaimedDelegations != 0 {
		t.Fatalf("an unexpired lease must block the claim: %+v", report)
	}
	h.clock.Advance(testLease - time.Second)
	if report := h.run(r); report.ClaimedDelegations != 0 {
		t.Fatalf("still within the lease: %+v", report)
	}
	h.clock.Advance(2 * time.Second)
	if report := h.run(r); report.ClaimedDelegations != 1 {
		t.Fatalf("expiry must be rechecked and claimed: %+v", report)
	}
	got := h.delegation(d.ID)
	if got.State != DelegationAccepted || got.Fence != d.Fence+1 {
		t.Fatalf("delegation = %+v", got)
	}
	// The old holder is fenced out even though it still believes it owns the row.
	_, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "c1", knownUsage(1, 1)))
	mustIs(t, err, ErrFenceMismatch)
	// The poll lease blocks an immediate second pass, then expires again.
	if report := h.run(r); report.ClaimedDelegations != 0 {
		t.Fatalf("poll interval not respected: %+v", report)
	}
	h.clock.Advance(testPoll + time.Second)
	if report := h.run(r); report.ClaimedDelegations != 1 {
		t.Fatalf("poll lease must expire: %+v", report)
	}
}

func TestReconcilerReleasesStaleAdmittedWithoutAnyStart(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	h.admit(root, "inv-1", "sess-a")
	control := &fakeControl{caps: ExecutionCapabilities{CanLookup: true, CanCancel: true}}
	h.clock.Advance(testLease + time.Second)
	report := h.run(h.reconciler(control, &fakeSubmitter{}, nil))
	if report.Abandoned != 1 || len(control.lookups) != 0 || control.cancelCount() != 0 {
		t.Fatalf("report=%+v lookups=%d", report, len(control.lookups))
	}
	if got := h.delegation("inv-1"); got.State != DelegationAbandoned || got.SlotHeld {
		t.Fatalf("delegation = %+v", got)
	}
	h.assertRootConsistent(root.ID)
}

func TestReconcilerInputRequiredAndCancelAcceptedAreNotExits(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	d := h.dispatch(root, "inv-1", "sess-a")
	phase := PhaseWaitingInput
	control := &fakeControl{caps: ExecutionCapabilities{CanLookup: true, CanCancel: true}}
	control.observe = func(ref ExecutionRef) (ExecutionObservation, error) {
		return ExecutionObservation{Phase: phase, ExecutionID: "exec-1"}, nil
	}
	r := h.reconciler(control, &fakeSubmitter{}, nil)

	h.clock.Advance(testLease + time.Second)
	h.run(r)
	if got := h.delegation(d.ID); got.State != DelegationWaitingInput || !got.SlotHeld || got.WaitSeq != 1 {
		t.Fatalf("input_required must keep the slot: %+v", got)
	}

	// User stops the root: the cancel is delivered and accepted, but that is not an exit.
	if _, err := h.svc.CancelRoot(h.ctx, h.principal, root.ID, "user stop"); err != nil {
		t.Fatal(err)
	}
	h.run(r)
	got := h.delegation(d.ID)
	if control.cancelCount() != 1 || got.State != DelegationCancelling || !got.SlotHeld {
		t.Fatalf("cancel accepted must not release the slot: cancels=%d %+v", control.cancelCount(), got)
	}
	if h.root(root.ID).State != RootCancelling || h.root(root.ID).ActiveCount != 1 {
		t.Fatalf("root = %+v", h.root(root.ID))
	}

	// More passes while it keeps running: no repeated cancel, still not an exit.
	phase = PhaseRunning
	for i := 0; i < 3; i++ {
		h.clock.Advance(testPoll + time.Second)
		h.run(r)
	}
	if got := h.delegation(d.ID); got.State != DelegationCancelling || !got.SlotHeld || control.cancelCount() != 1 {
		t.Fatalf("cancelling row = %+v cancels=%d", got, control.cancelCount())
	}
	// A lookup that loses track keeps the slot too.
	control.observe = observation(PhaseAbsent, nil)
	h.clock.Advance(testPoll + time.Second)
	h.run(r)
	if got := h.delegation(d.ID); !got.SlotHeld {
		t.Fatalf("absence after cancel is not an exit: %+v", got)
	}

	// Only real terminal evidence closes it and drains the root.
	control.observe = func(ExecutionRef) (ExecutionObservation, error) {
		return ExecutionObservation{Phase: PhaseTerminal, ExecutionID: "exec-1",
			Terminal: &TerminalEvidence{CompletionID: "c-cancel", State: DelegationCancelled, Usage: knownUsage(30, 30)}}, nil
	}
	h.clock.Advance(testPoll + time.Second)
	if report := h.run(r); len(report.Errors) != 0 {
		t.Fatalf("report = %+v", report)
	}
	if got := h.delegation(d.ID); got.State != DelegationCancelled || got.SlotHeld {
		t.Fatalf("delegation = %+v", got)
	}
	if got := h.root(root.ID); got.State != RootCancelled || got.ActiveCount != 0 {
		t.Fatalf("root = %+v", got)
	}
	h.assertRootConsistent(root.ID)
}

func TestReconcilerCancelRejectedKeepsSlotAndRetries(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	d := h.dispatch(root, "inv-1", "sess-a")
	attempts := 0
	control := &fakeControl{caps: ExecutionCapabilities{CanLookup: true, CanCancel: true}, observe: observation(PhaseRunning, nil)}
	control.cancelFn = func(ExecutionRef) error {
		attempts++
		if attempts < 3 {
			return errors.New("runner unreachable")
		}
		return nil
	}
	if _, err := h.svc.CancelRoot(h.ctx, h.principal, root.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	r := h.reconciler(control, &fakeSubmitter{}, nil)
	for i := 0; i < 3; i++ {
		h.run(r)
		h.clock.Advance(testPoll + time.Second)
	}
	if got := h.delegation(d.ID); got.State != DelegationCancelling || attempts != 3 {
		t.Fatalf("attempts=%d %+v", attempts, got)
	}
}

func TestReconcilerExpiredRootStopsAndNeverLaunchesNewWork(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	d := h.dispatch(root, "inv-1", "sess-a")
	queued := h.admit(root, "inv-2", "sess-b")
	control := &fakeControl{caps: ExecutionCapabilities{CanLookup: true, CanCancel: true}, observe: observation(PhaseRunning, nil)}
	r := h.reconciler(control, &fakeSubmitter{}, nil)

	h.clock.Advance(root.Limits.RootTTL + time.Second)
	report := h.run(r)
	if report.ExpiredRoots != 1 {
		t.Fatalf("report = %+v", report)
	}
	got := h.root(root.ID)
	if got.State != RootCancelling || got.StopKind != StopExpire {
		t.Fatalf("root = %+v", got)
	}
	// Local time never produces an exit: the running member is cancelled and verified.
	if dd := h.delegation(d.ID); dd.State.Terminal() || !dd.SlotHeld {
		t.Fatalf("running member = %+v", dd)
	}
	if q := h.delegation(queued.Delegation.ID); q.State != DelegationAbandoned {
		t.Fatalf("never-started member = %+v", q)
	}
	_, err := h.svc.BeginDispatch(h.ctx, queued.Delegation.ID, queued.Delegation.Fence)
	mustIs(t, err, ErrRootNotActive)
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "inv-3", "sess-a"))
	mustIs(t, err, ErrRootNotActive)

	control.observe = observation(PhaseTerminal, &TerminalEvidence{CompletionID: "c-exp", State: DelegationExpired})
	h.clock.Advance(testPoll + time.Second)
	h.run(r)
	if got := h.root(root.ID); got.State != RootExpired {
		t.Fatalf("root = %+v", got)
	}
}

func TestReconcilerRevocationVersusDependencyFailure(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	h.dispatch(root, "inv-1", "sess-a")
	control := &fakeControl{caps: ExecutionCapabilities{CanLookup: true, CanCancel: true}, observe: observation(PhaseRunning, nil)}
	r := h.reconciler(control, &fakeSubmitter{}, nil)

	// An ordinary dependency failure must not end the root.
	h.checker.set(AuthorityVerdict{}, errors.New("iam database down"))
	h.clock.Advance(2 * time.Minute)
	report := h.run(r)
	if report.AuthorityErrors != 1 || report.RevokedRoots != 0 || h.root(root.ID).State != RootActive {
		t.Fatalf("report=%+v root=%+v", report, h.root(root.ID))
	}
	// Neither does an inconclusive verdict or a bare "revoked" without evidence.
	h.checker.set(AuthorityVerdict{Revoked: true}, nil)
	h.clock.Advance(2 * time.Minute)
	report = h.run(r)
	if report.RevokedRoots != 0 || h.root(root.ID).State != RootActive {
		t.Fatalf("report=%+v", report)
	}
	// A valid verdict refreshes the check time.
	h.checker.set(AuthorityVerdict{Valid: true}, nil)
	h.clock.Advance(2 * time.Minute)
	before := h.root(root.ID).AuthorityCheckedAt
	h.run(r)
	if !h.root(root.ID).AuthorityCheckedAt.After(before) {
		t.Fatal("valid verdict must refresh authority_checked_at")
	}
	// Positive revocation with evidence stops the root and cancels the member.
	h.checker.set(AuthorityVerdict{Revoked: true, Evidence: "owner removed from workspace"}, nil)
	h.clock.Advance(2 * time.Minute)
	report = h.run(r)
	got := h.root(root.ID)
	if report.RevokedRoots != 1 || got.State != RootCancelling || got.StopKind != StopRevoke {
		t.Fatalf("report=%+v root=%+v", report, got)
	}
	h.run(r)
	if control.cancelCount() != 1 {
		t.Fatalf("the running member must be cancelled, cancels=%d", control.cancelCount())
	}
}

func TestOutboxIsAtLeastOnce(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	h.dispatch(root, "inv-1", "sess-a")
	control := &fakeControl{caps: ExecutionCapabilities{CanLookup: true}, observe: observation(PhaseRunning, nil)}
	publisher := &fakePublisher{fail: errors.New("bus down")}
	r := h.reconciler(control, &fakeSubmitter{}, publisher)

	report := h.run(r)
	if report.EventsPublished != 0 || len(report.Errors) == 0 {
		t.Fatalf("report = %+v", report)
	}
	h.clock.Advance(testLease + time.Second)
	publisher.fail = nil
	report = h.run(r)
	if report.EventsPublished < 2 {
		t.Fatalf("redelivery after lease expiry: %+v", report)
	}
	keys := map[string]bool{}
	for _, k := range publisher.keys {
		keys[k] = true
	}
	if !keys["root.opened"] || !keys["delegation.admitted:inv-1"] {
		t.Fatalf("published keys = %v", publisher.keys)
	}
	h.clock.Advance(testLease + time.Second)
	if report = h.run(r); report.EventsPublished != 0 {
		t.Fatalf("published events must not be delivered again: %+v", report)
	}
	events, err := h.repo.ClaimEvents(h.ctx, "x", testLease, 10)
	if err != nil || len(events) != 0 {
		t.Fatalf("leftover events = %v %v", events, err)
	}
	if err := h.repo.MarkPublished(h.ctx, 1, 99); !errors.Is(err, ErrFenceMismatch) {
		t.Fatalf("stale publish confirm = %v", err)
	}
}

func TestDelegationClaimsAreDisjointUnderConcurrency(t *testing.T) {
	h := newHarness(t)
	limits := testLimits()
	limits.MaxConcurrency, limits.MaxTotalDelegations = 6, 6
	h.setPolicy("ws-1", limits, true)
	root := h.openRoot("conv-1", "turn-1")
	for i := 0; i < 6; i++ {
		h.dispatch(root, fmt.Sprintf("inv-%d", i), "sess-a")
	}
	h.clock.Advance(testLease + time.Second)
	type claim struct {
		owner string
		ids   []string
	}
	out := make(chan claim, 6)
	for w := 0; w < 6; w++ {
		go func() {
			ds, err := h.repo.ClaimDelegations(h.ctx, fmt.Sprintf("w%d", w), testLease, 2)
			if err != nil {
				t.Errorf("claim: %v", err)
			}
			c := claim{owner: fmt.Sprintf("w%d", w)}
			for _, d := range ds {
				c.ids = append(c.ids, d.ID)
			}
			out <- c
		}()
	}
	seen := map[string]string{}
	for w := 0; w < 6; w++ {
		c := <-out
		for _, id := range c.ids {
			if prev, dup := seen[id]; dup {
				t.Fatalf("%s claimed by %s and %s", id, prev, c.owner)
			}
			seen[id] = c.owner
		}
	}
	if len(seen) != 6 {
		t.Fatalf("claimed %d of 6", len(seen))
	}
}

func TestDispatchHandsOffToShortObservationWhileProtectingInFlightStart(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-observe", "turn-1")
	control := &fakeControl{caps: ExecutionCapabilities{CanLookup: true}, observe: observation(PhaseRunning, nil)}
	r, err := NewReconciler(ReconcilerConfig{
		Repository: h.repo, Control: control, Submitter: &fakeSubmitter{}, Checker: h.checker,
		Owner: "recon-obs", LeaseTTL: testLease, PollInterval: time.Second, MaxPollInterval: 5 * time.Second,
		AuthorityInterval: time.Minute, BatchSize: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	var startChecks int
	req := DispatchRequest{RootID: root.ID, DelegationID: "inv-obs", CoordinatorID: root.CoordinatorID, TargetSessionID: "sess-a", Instruction: "run task"}
	d, err := h.svc.Dispatch(h.ctx, h.principal, req, starterFunc(func(ctx context.Context, _ identity.Principal, _ DispatchExecution) (ExecutionObservation, error) {
		inFlight := r.ObserveDelegations(ctx, root.ID, []string{"inv-obs"})
		startChecks = inFlight.ClaimedDelegations
		if rep := h.run(r); rep.ClaimedDelegations != 0 {
			t.Errorf("in-flight Start must stay fenced by dispatch lease: %+v", rep)
		}
		return ExecutionObservation{Phase: PhaseRunning, ExecutionID: "exec-inv-obs"}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if startChecks != 0 {
		t.Fatalf("ObserveDelegations preempted in-flight Start: %d", startChecks)
	}
	if d.State != DelegationAccepted || d.NextObserveAt == nil {
		t.Fatalf("accepted delegation missing next_observe_at: %+v", d)
	}
	if rep := h.run(r); rep.ClaimedDelegations != 0 {
		t.Fatalf("first observation ran before InitialObserveDelay: %+v", rep)
	}
	h.clock.Advance(InitialObserveDelay + 100*time.Millisecond)
	if rep := h.run(r); rep.ClaimedDelegations != 1 {
		t.Fatalf("expected observation after 1s without waiting for 2m lease: %+v", rep)
	}
	if got := h.delegation(d.ID); got.ObservePolls != 1 {
		t.Fatalf("expected observe_polls=1, got %+v", got)
	}
	h.clock.Advance(1500 * time.Millisecond)
	if rep := h.run(r); rep.ClaimedDelegations != 0 {
		t.Fatalf("expected 2s backoff after first poll: %+v", rep)
	}
	h.clock.Advance(600 * time.Millisecond)
	if rep := h.run(r); rep.ClaimedDelegations != 1 {
		t.Fatalf("expected second observation at 2s backoff: %+v", rep)
	}
	if got := h.delegation(d.ID); got.ObservePolls != 2 {
		t.Fatalf("expected observe_polls=2, got %+v", got)
	}
	h.clock.Advance(4 * time.Second)
	if rep := h.run(r); rep.ClaimedDelegations != 0 {
		t.Fatalf("expected 5s backoff after second poll: %+v", rep)
	}
	control.observe = func(ExecutionRef) (ExecutionObservation, error) {
		return ExecutionObservation{
			Phase: PhaseTerminal, ExecutionID: "exec-inv-obs",
			Terminal: &TerminalEvidence{CompletionID: "c-obs", State: DelegationSucceeded, Usage: knownUsage(5, 5)},
		}, nil
	}
	obsReport := r.ObserveDelegations(h.ctx, root.ID, []string{"inv-obs"})
	if obsReport.ClaimedDelegations != 1 || obsReport.Completed != 1 {
		t.Fatalf("expected immediate settlement on receipt poke: %+v", obsReport)
	}
	if got := h.delegation(d.ID); got.State != DelegationSucceeded || got.SlotHeld {
		t.Fatalf("expected terminal succeeded without waiting for lease/backoff: %+v", got)
	}
}
