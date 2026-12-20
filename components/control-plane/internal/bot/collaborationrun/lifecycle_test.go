package collaborationrun

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBeginDispatchGrantsStartOnceAndReplayNeverRegrants(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	a := h.admit(root, "inv-1", "sess-a")

	d, err := h.svc.BeginDispatch(h.ctx, "inv-1", a.Delegation.Fence)
	if err != nil || d.State != DelegationDispatching {
		t.Fatalf("begin dispatch = %+v %v", d, err)
	}
	// A retry (for example after a crash) sees the stored fact but is never
	// allowed to send Start again.
	replay, err := h.svc.BeginDispatch(h.ctx, "inv-1", a.Delegation.Fence)
	mustIs(t, err, ErrAlreadyDispatched)
	if replay.State != DelegationDispatching {
		t.Fatalf("replay must still expose the stored state: %+v", replay)
	}
	_, err = h.svc.BeginDispatch(h.ctx, "inv-1", a.Delegation.Fence+1)
	mustIs(t, err, ErrFenceMismatch)

	// A replayed Admit of a dispatching delegation does not re-grant Start either.
	again := h.admit(root, "inv-1", "sess-a")
	if !again.Replayed || again.Delegation.State != DelegationDispatching {
		t.Fatalf("admit replay = %+v", again)
	}
}

func TestBeginDispatchRefusesExpiredLeaseStoppedRootAndExpiredRoot(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")

	// Lease expired although nobody else claimed the fence yet.
	a := h.admit(root, "lease-1", "sess-a")
	h.clock.Advance(testLease + time.Second)
	_, err := h.svc.BeginDispatch(h.ctx, "lease-1", a.Delegation.Fence)
	mustIs(t, err, ErrLeaseExpired)
	if got := h.delegation("lease-1"); got.State != DelegationAdmitted {
		t.Fatalf("an expired lease must not dispatch: %+v", got)
	}

	// Root stopped: never dispatches, the row is abandoned and the slot returns.
	root2 := h.openRoot("conv-2", "turn-2")
	b := h.admit(root2, "stop-1", "sess-a")
	if _, err := h.svc.CancelRoot(h.ctx, h.principal, root2.ID, "user stop"); err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.BeginDispatch(h.ctx, "stop-1", b.Delegation.Fence)
	mustIs(t, err, ErrRootNotActive)
	if got := h.delegation("stop-1"); got.State != DelegationAbandoned || got.SlotHeld || got.ReservedTokens != 0 {
		t.Fatalf("stopped root must abandon the row: %+v", got)
	}
	h.assertRootConsistent(root2.ID)

	// Root TTL passed before Start was granted.
	root3 := h.openRoot("conv-3", "turn-3")
	c := h.admit(root3, "ttl-1", "sess-a")
	if err := h.repo.Lease(h.ctx, "ttl-1", c.Delegation.Fence, 24*time.Hour, ""); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(root3.Limits.RootTTL + time.Second)
	_, err = h.svc.BeginDispatch(h.ctx, "ttl-1", c.Delegation.Fence)
	mustIs(t, err, ErrRootNotActive)
	if got := h.delegation("ttl-1"); got.State != DelegationAbandoned {
		t.Fatalf("expired root must not dispatch: %+v", got)
	}
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root3, "ttl-2", "sess-a"))
	mustIs(t, err, ErrDeadlineExceeded)
	h.assertRootConsistent(root3.ID)
}

func TestLockWaitCannotCarryStaleTimeIntoEffects(t *testing.T) {
	t.Run("BeginDispatch blocked past the lease", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		a := h.admit(root, "inv-1", "sess-a")
		release := h.holdRoot(root.ID)
		err := h.blockedCall(release, func() { h.clock.Advance(testLease + time.Second) }, func() error {
			_, err := h.svc.BeginDispatch(h.ctx, "inv-1", a.Delegation.Fence)
			return err
		})
		mustIs(t, err, ErrLeaseExpired)
		if got := h.delegation("inv-1"); got.State != DelegationAdmitted {
			t.Fatalf("Start was granted on a stale clock: %+v", got)
		}
	})
	t.Run("BeginDispatch blocked past the root TTL", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		a := h.admit(root, "inv-1", "sess-a")
		if err := h.repo.Lease(h.ctx, "inv-1", a.Delegation.Fence, 48*time.Hour, ""); err != nil {
			t.Fatal(err)
		}
		release := h.holdRoot(root.ID)
		err := h.blockedCall(release, func() { h.clock.Advance(root.Limits.RootTTL + time.Second) }, func() error {
			_, err := h.svc.BeginDispatch(h.ctx, "inv-1", a.Delegation.Fence)
			return err
		})
		mustIs(t, err, ErrRootNotActive)
		if got := h.delegation("inv-1"); got.State != DelegationAbandoned {
			t.Fatalf("expired root granted Start: %+v", got)
		}
	})
	t.Run("Admit blocked past the root TTL", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		release := h.holdRoot(root.ID)
		err := h.blockedCall(release, func() { h.clock.Advance(root.Limits.RootTTL + time.Second) }, func() error {
			_, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "inv-1", "sess-a"))
			return err
		})
		mustIs(t, err, ErrDeadlineExceeded)
		h.assertRootConsistent(root.ID)
		if h.root(root.ID).AdmittedCount != 0 {
			t.Fatal("admission slipped past the deadline")
		}
	})
	t.Run("Admit blocked past the enforcement proof", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		h.enf.override = func(p *EnforcementProof) { p.ExpiresAt = p.ExpiresAt.Add(-time.Hour + 5*time.Second) }
		release := h.holdRoot(root.ID)
		err := h.blockedCall(release, func() { h.clock.Advance(time.Minute) }, func() error {
			_, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "inv-1", "sess-a"))
			return err
		})
		mustIs(t, err, ErrEnforcementUnavailable)
		h.assertRootConsistent(root.ID)
	})
	t.Run("Complete blocked past the lease", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		d := h.dispatch(root, "inv-1", "sess-a")
		release := h.holdRoot(root.ID)
		err := h.blockedCall(release, func() { h.clock.Advance(testLease + time.Second) }, func() error {
			_, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "c1", knownUsage(10, 10)))
			return err
		})
		mustIs(t, err, ErrLeaseExpired)
		if got := h.delegation("inv-1"); !got.SlotHeld {
			t.Fatalf("stale holder settled the delegation: %+v", got)
		}
	})
	t.Run("MarkAccepted blocked past the lease", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		d := h.dispatch(root, "inv-1", "sess-a")
		release := h.holdRow(`SELECT id FROM collaboration_delegations WHERE id = $1 FOR UPDATE`, d.ID)
		err := h.blockedCall(release, func() { h.clock.Advance(testLease + time.Second) }, func() error {
			_, err := h.svc.MarkAccepted(h.ctx, d.ID, d.Fence, "exec-1")
			return err
		})
		mustIs(t, err, ErrLeaseExpired)
		if got := h.delegation("inv-1"); got.State != DelegationDispatching || got.ExecutionID != "" {
			t.Fatalf("stale write landed: %+v", got)
		}
	})
	t.Run("MarkCancelling blocked past the lease", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		d := h.dispatch(root, "inv-1", "sess-a")
		release := h.holdRow(`SELECT id FROM collaboration_delegations WHERE id = $1 FOR UPDATE`, d.ID)
		err := h.blockedCall(release, func() { h.clock.Advance(testLease + time.Second) }, func() error {
			_, err := h.repo.MarkCancelling(h.ctx, d.ID, d.Fence)
			return err
		})
		mustIs(t, err, ErrLeaseExpired)
	})
	t.Run("Lease blocked past the lease", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		d := h.dispatch(root, "inv-1", "sess-a")
		release := h.holdRow(`SELECT id FROM collaboration_delegations WHERE id = $1 FOR UPDATE`, d.ID)
		err := h.blockedCall(release, func() { h.clock.Advance(testLease + time.Second) }, func() error {
			return h.svc.ExtendLease(h.ctx, d.ID, d.Fence)
		})
		mustIs(t, err, ErrLeaseExpired)
	})
	t.Run("RegisterContinuation blocked past the root TTL", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		d := h.dispatch(root, "inv-1", "sess-a")
		if _, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "c1", knownUsage(10, 10))); err != nil {
			t.Fatal(err)
		}
		release := h.holdRoot(root.ID)
		err := h.blockedCall(release, func() { h.clock.Advance(root.Limits.RootTTL + time.Second) }, func() error {
			_, err := h.svc.RegisterContinuation(h.ctx, h.principal, root.ID, "batch-1", []string{"inv-1"})
			return err
		})
		mustIs(t, err, ErrDeadlineExceeded)
		if h.count(`SELECT count(*) FROM collaboration_continuations`) != 0 {
			t.Fatal("a continuation was registered after the root expired")
		}
	})
	t.Run("ConfirmContinuation blocked past the lease", func(t *testing.T) {
		h := newHarness(t)
		root := h.openRoot("conv-1", "turn-1")
		d := h.dispatch(root, "inv-1", "sess-a")
		if _, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "c1", knownUsage(10, 10))); err != nil {
			t.Fatal(err)
		}
		ticket, err := h.svc.RegisterContinuation(h.ctx, h.principal, root.ID, "batch-1", []string{"inv-1"})
		if err != nil {
			t.Fatal(err)
		}
		release := h.holdRow(`SELECT id FROM collaboration_continuations WHERE id = 'batch-1' FOR UPDATE`)
		err = h.blockedCall(release, func() { h.clock.Advance(testLease + time.Second) }, func() error {
			return h.svc.ConfirmContinuation(h.ctx, "batch-1", ticket.Continuation.Fence, "turn-1")
		})
		mustIs(t, err, ErrLeaseExpired)
		if got, _ := h.repo.GetContinuation(h.ctx, "batch-1"); got.State != ContinuationSubmitting {
			t.Fatalf("stale confirm landed: %+v", got)
		}
	})
	t.Run("MarkPublished blocked past the lease", func(t *testing.T) {
		h := newHarness(t)
		h.openRoot("conv-1", "turn-1")
		events, err := h.repo.ClaimEvents(h.ctx, "pub", testLease, 10)
		if err != nil || len(events) == 0 {
			t.Fatalf("events = %v %v", events, err)
		}
		release := h.holdRow(`SELECT id FROM collaboration_outbox WHERE id = $1 FOR UPDATE`, events[0].ID)
		err = h.blockedCall(release, func() { h.clock.Advance(testLease + time.Second) }, func() error {
			return h.repo.MarkPublished(h.ctx, events[0].ID, events[0].Fence)
		})
		mustIs(t, err, ErrLeaseExpired)
	})
}

func TestStopCancelsRunningWorkWithoutFakingExit(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	running := h.dispatch(root, "run-1", "sess-a")
	queued := h.admit(root, "queued-1", "sess-b")

	stopped, err := h.svc.CancelRoot(h.ctx, h.principal, root.ID, "user stop")
	if err != nil {
		t.Fatal(err)
	}
	if stopped.State != RootCancelling || stopped.StopKind != StopCancel || stopped.TerminalAt != nil {
		t.Fatalf("a root with a running member is only cancelling: %+v", stopped)
	}
	if got := h.delegation(queued.Delegation.ID); got.State != DelegationAbandoned || got.ReservedTokens != 0 {
		t.Fatalf("never-started work must be released at once: %+v", got)
	}
	got := h.delegation(running.ID)
	if !got.SlotHeld || got.State != DelegationDispatching || got.CancelRequestedAt == nil {
		t.Fatalf("running work must be marked for cancellation but keep its slot: %+v", got)
	}
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "after-stop", "sess-a"))
	mustIs(t, err, ErrRootNotActive)

	// The stop handed the running member to the reconciler: the old holder's
	// fence no longer works, and only real evidence drains the root.
	_, err = h.svc.Complete(h.ctx, running.ID, running.Fence, evidence(DelegationCancelled, "c-run", knownUsage(50, 50)))
	mustIs(t, err, ErrLeaseExpired)
	claimed := h.claim(running.ID)
	if _, err := h.svc.Complete(h.ctx, running.ID, claimed.Fence, evidence(DelegationCancelled, "c-run", knownUsage(50, 50))); err != nil {
		t.Fatal(err)
	}
	final := h.root(root.ID)
	if final.State != RootCancelled || final.TerminalAt == nil || final.ActiveCount != 0 {
		t.Fatalf("root = %+v", final)
	}
	h.assertRootConsistent(root.ID)

	// A late, different result can neither revive the root nor register a continuation.
	late, err := h.svc.Complete(h.ctx, running.ID, running.Fence, evidence(DelegationSucceeded, "c-late", knownUsage(1, 1)))
	if err != nil || late.Outcome != CompletionLate {
		t.Fatalf("late = %+v %v", late, err)
	}
	if h.root(root.ID).State != RootCancelled {
		t.Fatal("late result revived the root")
	}
	_, err = h.svc.RegisterContinuation(h.ctx, h.principal, root.ID, "late-batch", []string{running.ID})
	mustIs(t, err, ErrRootNotActive)
	if n := h.count(`SELECT count(*) FROM collaboration_outbox WHERE event_type = 'delegation.late_result_ignored'`); n != 1 {
		t.Fatalf("late result audit events = %d", n)
	}
	// Repeating the stop is idempotent.
	again, changed, err := h.repo.RequestStop(h.ctx, root.ID, StopCancel, "again")
	if err != nil || changed || again.State != RootCancelled {
		t.Fatalf("second stop = %+v %v %v", again, changed, err)
	}
}

func TestExpireOnlyHonoredAfterTheFrozenDeadline(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	d := h.dispatch(root, "run-1", "sess-a")
	if _, changed, err := h.repo.RequestStop(h.ctx, root.ID, StopExpire, "early"); err != nil || changed {
		t.Fatalf("an early expire must be a no-op: %v %v", changed, err)
	}
	if h.root(root.ID).State != RootActive {
		t.Fatal("root expired before its deadline")
	}
	h.clock.Advance(root.Limits.RootTTL + time.Second)
	stopped, changed, err := h.repo.RequestStop(h.ctx, root.ID, StopExpire, "ttl")
	if err != nil || !changed || stopped.State != RootCancelling || stopped.StopKind != StopExpire {
		t.Fatalf("expire = %+v %v %v", stopped, changed, err)
	}
	// Time alone never marks a running member terminal or frees its slot.
	if got := h.delegation(d.ID); !got.SlotHeld || got.State.Terminal() || got.CancelRequestedAt == nil {
		t.Fatalf("expiry must not fake an exit: %+v", got)
	}
	if h.root(root.ID).State != RootCancelling {
		t.Fatal("root must wait for real evidence")
	}
	// Even after the lease long expired, evidence from the reconciler's claim is required.
	claimed, err := h.repo.ClaimDelegations(h.ctx, "recon", testLease, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim = %v %v", claimed, err)
	}
	if _, err := h.repo.Complete(h.ctx, d.ID, claimed[0].Fence, evidence(DelegationExpired, "c-exp", Usage{})); err != nil {
		t.Fatal(err)
	}
	if got := h.root(root.ID); got.State != RootExpired {
		t.Fatalf("root = %+v", got)
	}
}

func TestParentChildCancelRace(t *testing.T) {
	h := newHarness(t)
	limits := testLimits()
	limits.MaxConcurrency, limits.MaxTotalDelegations = 6, 6
	limits.WindowMaxRoots, limits.WindowMaxDelegations, limits.WindowMaxTokens, limits.WindowMaxCostMicros = 100, 100, 1000000, 1000000
	h.setPolicy("ws-1", limits, true)
	for round := 0; round < 12; round++ {
		root := h.openRootIn("ws-1", fmt.Sprintf("conv-r%d", round), fmt.Sprintf("turn-r%d", round), "sess-a", "sess-b")
		var admitted []Admission
		for i := 0; i < 3; i++ {
			admitted = append(admitted, h.admit(root, fmt.Sprintf("r%d-%d", round, i), "sess-a"))
		}
		var wg sync.WaitGroup
		errs := make([]error, len(admitted))
		for i, a := range admitted {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = h.svc.BeginDispatch(h.ctx, a.Delegation.ID, a.Delegation.Fence)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = h.repo.RequestStop(h.ctx, root.ID, StopCancel, "race")
		}()
		wg.Wait()
		for i, a := range admitted {
			d := h.delegation(a.Delegation.ID)
			switch d.State {
			case DelegationDispatching:
				if errs[i] != nil || d.CancelRequestedAt == nil {
					t.Fatalf("round %d: a dispatching row must have been granted Start and be marked for cancel: %+v err=%v", round, d, errs[i])
				}
			case DelegationAbandoned:
				if !errors.Is(errs[i], ErrRootNotActive) && errs[i] != nil {
					t.Fatalf("round %d: abandoned row got %v", round, errs[i])
				}
				if errs[i] == nil {
					t.Fatalf("round %d: Start was granted for an abandoned row", round)
				}
			default:
				t.Fatalf("round %d: unexpected state %+v", round, d)
			}
		}
		h.assertRootConsistent(root.ID)
		got := h.root(root.ID)
		if got.State == RootCancelled && got.ActiveCount != 0 {
			t.Fatalf("round %d: drained root with active slots: %+v", round, got)
		}
		// Drain what is left through real evidence.
		// ClaimDelegations 会领取整批；保留每个 fence，不能逐项调用并丢弃同批其他项的租约。
		claims, err := h.repo.ClaimDelegations(h.ctx, "race-drain", testLease, 100)
		if err != nil {
			t.Fatal(err)
		}
		byID := make(map[string]Delegation, len(claims))
		for _, d := range claims {
			byID[d.ID] = d
		}
		for i, a := range admitted {
			if d := h.delegation(a.Delegation.ID); d.State == DelegationDispatching {
				claimed, ok := byID[d.ID]
				if !ok {
					t.Fatalf("dispatching delegation %s was not claimed", d.ID)
				}
				d = claimed
				if _, err := h.repo.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationCancelled, fmt.Sprintf("cr%d-%d", round, i), Usage{})); err != nil {
					t.Fatal(err)
				}
			}
		}
		if h.root(root.ID).State != RootCancelled {
			t.Fatalf("round %d: root did not drain to cancelled: %+v", round, h.root(root.ID))
		}
		h.assertRootConsistent(root.ID)
	}
}

func TestSettlementUnknownExactAndIdempotent(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")

	unknown := h.dispatch(root, "inv-unknown", "sess-a")
	res, err := h.svc.Complete(h.ctx, unknown.ID, unknown.Fence, evidence(DelegationSucceeded, "c-unknown", Usage{}))
	if err != nil {
		t.Fatal(err)
	}
	if d := res.Delegation; d.SettledTokens != 1000 || d.SettledCostMicros != 1000 || d.UsageKnown || d.UsageAnomaly != anomalyUnknown || d.ReservedTokens != 0 {
		t.Fatalf("unknown usage must keep the full reservation: %+v", d)
	}
	if res.Root.AdmissionBlocked {
		t.Fatal("unknown usage alone must not block the root")
	}

	exact := h.dispatch(root, "inv-exact", "sess-a")
	res, err = h.svc.Complete(h.ctx, exact.ID, exact.Fence, evidence(DelegationSucceeded, "c-exact", knownUsage(250, 400)))
	if err != nil {
		t.Fatal(err)
	}
	if d := res.Delegation; d.SettledTokens != 250 || d.SettledCostMicros != 400 || !d.UsageKnown || d.OverageTokens != 0 {
		t.Fatalf("exact usage = %+v", d)
	}
	if res.Root.SettledTokens != 1250 || res.Root.SettledCostMicros != 1400 || res.Root.ReservedTokens != 0 {
		t.Fatalf("root = %+v", res.Root)
	}

	// Idempotent settlement: the same evidence changes nothing.
	before := h.root(root.ID)
	replay, err := h.svc.Complete(h.ctx, exact.ID, exact.Fence, evidence(DelegationSucceeded, "c-exact", knownUsage(250, 400)))
	if err != nil || replay.Outcome != CompletionReplayed {
		t.Fatalf("replay = %+v %v", replay, err)
	}
	if after := h.root(root.ID); after.SettledTokens != before.SettledTokens || after.Revision != before.Revision || after.ActiveCount != before.ActiveCount {
		t.Fatalf("replayed settlement changed the root: %+v vs %+v", before, after)
	}
	h.assertRootConsistent(root.ID)
}

func TestSettlementOverageIsRecordedBlocksAdmissionAndIsNotErased(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	d := h.dispatch(root, "inv-over", "sess-a")
	res, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationFailed, "c-over", knownUsage(1800, 1300)))
	if err != nil {
		t.Fatal(err)
	}
	if res.Delegation.OverageTokens != 800 || res.Delegation.OverageCostMicros != 300 || res.Delegation.SettledTokens != 1800 {
		t.Fatalf("delegation = %+v", res.Delegation)
	}
	got := res.Root
	if got.OverageTokens != 800 || got.OverageCostMicros != 300 || got.SettledTokens != 1800 || !got.AdmissionBlocked || got.BlockReason != "overage" {
		t.Fatalf("overage must be recorded and block the root: %+v", got)
	}
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "next", "sess-a"))
	mustIs(t, err, ErrAdmissionBlocked)

	// The window remembers the overage as usage.
	var tokens int64
	if err := h.pool.QueryRow(h.ctx, `SELECT reserved_tokens FROM collaboration_window_usage WHERE scope_kind = 'owner'`).Scan(&tokens); err != nil {
		t.Fatal(err)
	}
	if tokens != 1800 {
		t.Fatalf("owner window tokens = %d, want reservation 1000 + overage 800", tokens)
	}
	// The database refuses an unblocked root that exceeds its budget.
	if _, err := h.pool.Exec(h.ctx, `UPDATE collaboration_roots SET admission_blocked = false WHERE id = $1`, root.ID); err == nil {
		t.Fatal("database accepted overage without a block")
	}
	h.assertRootConsistent(root.ID)
}

func TestSettlementCurrencyMismatchKeepsRawReportAndNeedsReconciliation(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	d := h.dispatch(root, "inv-cny", "sess-a")
	usage := Usage{TokensKnown: true, Tokens: 300, CostKnown: true, CostMicros: 987654321, Currency: "CNY"}
	res, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "c-cny", usage))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Delegation
	if got.SettledCostMicros != 1000 || got.SettledTokens != 300 || got.UsageKnown || got.UsageAnomaly != anomalyCurrencyChange {
		t.Fatalf("mismatched currency must charge the full reservation: %+v", got)
	}
	if got.ReportedCostMicros == nil || *got.ReportedCostMicros != 987654321 || got.ReportedCurrency != "CNY" || got.ReportedTokens == nil || *got.ReportedTokens != 300 {
		t.Fatalf("the raw report must be kept verbatim: %+v", got)
	}
	if !res.Root.AdmissionBlocked || res.Root.BlockReason != "usage_reconciliation_required" {
		t.Fatalf("root must stop admitting until reconciled: %+v", res.Root)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_outbox WHERE event_type = 'delegation.usage_anomaly'`); n != 1 {
		t.Fatalf("usage anomaly audit events = %d", n)
	}
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "next", "sess-a"))
	mustIs(t, err, ErrAdmissionBlocked)

	// A wildly out-of-range report is kept and reviewed, not a Complete failure.
	d2 := h.dispatch(h.openRoot("conv-2", "turn-2"), "inv-huge", "sess-a")
	res, err = h.svc.Complete(h.ctx, d2.ID, d2.Fence, evidence(DelegationSucceeded, "c-huge", Usage{TokensKnown: true, Tokens: 1<<63 - 1, CostKnown: true, CostMicros: 5, Currency: "USD"}))
	if err != nil || res.Delegation.UsageAnomaly != anomalyOutOfRange || res.Delegation.SettledTokens != 1000 || *res.Delegation.ReportedTokens != 1<<63-1 {
		t.Fatalf("out of range = %+v %v", res.Delegation, err)
	}
}

func TestConcurrentSettlementIsExactlyOnce(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	d := h.dispatch(root, "inv-1", "sess-a")
	const workers = 10
	var applied, replayed atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "c1", knownUsage(700, 200)))
			if err != nil {
				t.Errorf("complete: %v", err)
				return
			}
			switch res.Outcome {
			case CompletionApplied:
				applied.Add(1)
			case CompletionReplayed:
				replayed.Add(1)
			}
		}()
	}
	wg.Wait()
	if applied.Load() != 1 || replayed.Load() != workers-1 {
		t.Fatalf("applied=%d replayed=%d", applied.Load(), replayed.Load())
	}
	if got := h.root(root.ID); got.SettledTokens != 700 || got.ActiveCount != 0 {
		t.Fatalf("root = %+v", got)
	}
	h.assertRootConsistent(root.ID)
}

func TestConcurrentDeductionAcrossDelegations(t *testing.T) {
	h := newHarness(t)
	limits := testLimits()
	limits.MaxConcurrency, limits.MaxTotalDelegations = 6, 6
	h.setPolicy("ws-1", limits, true)
	root := h.openRoot("conv-1", "turn-1")
	var ds []Delegation
	for i := 0; i < 6; i++ {
		ds = append(ds, h.dispatch(root, fmt.Sprintf("d-%d", i), "sess-a"))
	}
	var wg sync.WaitGroup
	for i, d := range ds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, fmt.Sprintf("c-%d", i), knownUsage(int64(100*(i+1)), int64(50*(i+1))))); err != nil {
				t.Errorf("complete %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	got := h.root(root.ID)
	if got.SettledTokens != 2100 || got.SettledCostMicros != 1050 || got.ActiveCount != 0 || got.ReservedTokens != 0 {
		t.Fatalf("concurrent settlement lost an update: %+v", got)
	}
	h.assertRootConsistent(root.ID)
}
