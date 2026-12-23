package collaborationrun

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestAdmitReservesFromFrozenRootAndReplayDoesNotCountTwice(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	a := h.admit(root, "inv-1", "sess-a")
	d := a.Delegation
	if d.State != DelegationAdmitted || !d.SlotHeld || d.Fence != 1 || d.Depth != 1 || d.Kind != KindDelegate || d.TaskID != "inv-1" {
		t.Fatalf("delegation = %+v", d)
	}
	if d.ReservedTokens != 1000 || d.ReservedCostMicros != 1000 || d.TargetAgentID != "agent-sess-a" || d.Execution.Generation != 1 {
		t.Fatalf("reservation/target not frozen from the root: %+v", d)
	}
	if a.Limits.MaxTokens != 1000 || a.Limits.Currency != "USD" || !a.Limits.DeadlineAt.Equal(root.DeadlineAt) {
		t.Fatalf("limits must come from the frozen root: %+v", a.Limits)
	}
	before := h.root(root.ID)

	replay := h.admit(root, "inv-1", "sess-a")
	if !replay.Replayed || replay.Delegation.ID != d.ID {
		t.Fatalf("replay = %+v", replay)
	}
	after := h.root(root.ID)
	if after.AdmittedCount != before.AdmittedCount || after.ReservedTokens != before.ReservedTokens || after.ActiveCount != before.ActiveCount {
		t.Fatalf("a stable retry changed counters: before=%+v after=%+v", before, after)
	}

	other := h.admitReq(root, "inv-1", "sess-b")
	_, err := h.svc.Admit(h.ctx, h.principal, other)
	mustIs(t, err, ErrIdempotencyConflict)
	payload := h.admitReq(root, "inv-1", "sess-a")
	payload.InputSHA256 = inputSHA("another payload")
	_, err = h.svc.Admit(h.ctx, h.principal, payload)
	mustIs(t, err, ErrIdempotencyConflict)
	h.assertRootConsistent(root.ID)
}

func TestAdmitLastBudgetRace(t *testing.T) {
	h := newHarness(t)
	limits := testLimits()
	limits.MaxConcurrency, limits.MaxTotalDelegations = 8, 8
	limits.MaxTotalTokens, limits.MaxTotalCostMicros = 2000, 8000 // token budget fits exactly two
	limits.WindowMaxDelegations, limits.WindowMaxTokens, limits.WindowMaxCostMicros = 16, 16000, 16000
	h.setPolicy("ws-1", limits, true)
	root := h.openRoot("conv-1", "turn-1")

	const workers = 16
	results := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, results[i] = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, fmt.Sprintf("race-%02d", i), "sess-a"))
		}()
	}
	close(start)
	wg.Wait()
	var ok, budget int
	for _, err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrTokenBudget):
			budget++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 2 || budget != workers-2 {
		t.Fatalf("admitted %d, token-budget refusals %d", ok, budget)
	}
	got := h.root(root.ID)
	if got.ReservedTokens != 2000 || got.AdmittedCount != 2 || got.ActiveCount != 2 {
		t.Fatalf("root = %+v", got)
	}
	h.assertRootConsistent(root.ID)
}

func TestAdmitConcurrencyAndTotalRaces(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*Limits)
		want   error
		allow  int
	}{
		"concurrency": {func(l *Limits) { l.MaxConcurrency = 2 }, ErrConcurrencyLimit, 2},
		"total":       {func(l *Limits) { l.MaxTotalDelegations, l.MaxConcurrency = 3, 3 }, ErrConcurrencyLimit, 3},
		"cost":        {func(l *Limits) { l.MaxTotalCostMicros, l.MaxConcurrency, l.MaxTotalDelegations = 3000, 6, 6 }, ErrCostBudget, 3},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			limits := testLimits()
			limits.MaxTotalTokens = 100000
			limits.WindowMaxTokens = 100000
			tc.mutate(&limits)
			h.setPolicy("ws-1", limits, true)
			root := h.openRoot("conv-1", "turn-1")
			const workers = 12
			results := make([]error, workers)
			var wg sync.WaitGroup
			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, results[i] = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, fmt.Sprintf("c-%02d", i), "sess-b"))
				}()
			}
			wg.Wait()
			ok := 0
			for _, err := range results {
				if err == nil {
					ok++
				} else if !errors.Is(err, ErrConcurrencyLimit) && !errors.Is(err, ErrTotalDelegationLimit) && !errors.Is(err, ErrCostBudget) {
					t.Fatalf("unexpected error: %v", err)
				}
			}
			if ok != tc.allow {
				t.Fatalf("admitted %d, want %d", ok, tc.allow)
			}
			h.assertRootConsistent(root.ID)
		})
	}
}

func TestQueuedAndUnknownDelegationsStayInsideTheConcurrencyBudget(t *testing.T) {
	h := newHarness(t)
	limits := testLimits()
	limits.MaxConcurrency = 1
	h.setPolicy("ws-1", limits, true)
	root := h.openRoot("conv-1", "turn-1")
	d := h.dispatch(root, "inv-1", "sess-a")

	// admitted-but-unsent and dispatched-but-unknown both hold the only slot.
	_, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "inv-2", "sess-b"))
	mustIs(t, err, ErrConcurrencyLimit)
	if _, err := h.repo.MarkUnknown(h.ctx, d.ID, d.Fence, "lost"); err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "inv-2", "sess-b"))
	mustIs(t, err, ErrConcurrencyLimit)
	if got := h.delegation(d.ID); !got.SlotHeld || got.State != DelegationUnknown {
		t.Fatalf("unknown delegation must keep its slot: %+v", got)
	}
}

func TestDepthOneSelfSecondLevelAndCycle(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")

	// A participant (agent-sess-a) tries to delegate onward: depth two.
	req := h.admitReq(root, "deep-1", "sess-b")
	req.CoordinatorID = "agent-sess-a"
	_, err := h.svc.Admit(h.ctx, h.principal, req)
	mustIs(t, err, ErrDepthExceeded)

	// A participant delegating back to the coordinator (a cycle) is also depth two
	// and the coordinator is not even a frozen target.
	req = h.admitReq(root, "cycle-1", "sess-coord")
	req.CoordinatorID = "agent-sess-b"
	_, err = h.svc.Admit(h.ctx, h.principal, req)
	mustIs(t, err, ErrDepthExceeded)

	// A stranger is not the coordinator.
	req = h.admitReq(root, "stranger-1", "sess-a")
	req.CoordinatorID = "agent-unknown"
	_, err = h.svc.Admit(h.ctx, h.principal, req)
	mustIs(t, err, ErrNotCoordinator)

	// The coordinator addressing its own session or any session outside the frozen set.
	h.addTarget("ws-1", "conv-1", "sess-coord", "coord-agent")
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "self-1", "sess-coord"))
	mustIs(t, err, ErrTargetNotInRoot)
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "outside-1", "sess-outside"))
	mustIs(t, err, ErrTargetNotInRoot)

	// The repository itself also refuses a self delegation and depth two.
	_, err = h.repo.Admit(h.ctx, AdmitInput{RootID: root.ID, DelegationID: "raw-self", CoordinatorID: root.CoordinatorID, TargetSessionID: "sess-a",
		InputSHA256: inputSHA("x"), RequestDigest: "d", Live: Participant{}, EnforcementExpiresAt: root.DeadlineAt, LeaseOwner: "o", LeaseTTL: testLease})
	mustIs(t, err, ErrTargetMismatch)

	// Database CHECKs are the last line of defence.
	for name, sql := range map[string]string{
		"self":  `UPDATE collaboration_delegations SET target_agent_id = coordinator_id WHERE id = 'ok-1'`,
		"depth": `UPDATE collaboration_delegations SET depth = 2 WHERE id = 'ok-1'`,
		"state": `UPDATE collaboration_delegations SET state = 'future_state' WHERE id = 'ok-1'`,
		"slot":  `UPDATE collaboration_delegations SET slot_held = false WHERE id = 'ok-1'`,
	} {
		h.admit(root, "ok-1", "sess-a")
		if _, err := h.pool.Exec(h.ctx, sql); err == nil {
			t.Fatalf("%s: database accepted an invalid row", name)
		}
	}
	if _, err := h.pool.Exec(h.ctx, `UPDATE collaboration_roots SET max_depth = 2 WHERE id = $1`, root.ID); err == nil {
		t.Fatal("database accepted max_depth 2")
	}
	h.assertRootConsistent(root.ID)
}

func TestAdmitRejectsIdentityScopeVersionAndGenerationMismatch(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	for name, mutate := range map[string]func(*Participant){
		"release digest":     func(p *Participant) { p.ReleaseDigest = "rewritten" },
		"release id":         func(p *Participant) { p.ReleaseID = "rel-other" },
		"release version":    func(p *Participant) { p.ReleaseVersion = "v2" },
		"agent":              func(p *Participant) { p.AgentID = "agent-swapped" },
		"machine generation": func(p *Participant) { p.Execution.Generation = 2 },
		"machine id":         func(p *Participant) { p.Execution.ID = "env-other" },
		"machine kind":       func(p *Participant) { p.Execution.Kind = TargetPersonalMachine },
		"owner":              func(p *Participant) { p.OwnerUserID = "user-2" },
		"organization":       func(p *Participant) { p.OrganizationID = "org-2" },
		"workspace":          func(p *Participant) { p.WorkspaceID = "ws-2" },
		"project id":         func(p *Participant) { p.Project.ID = "conv-other" },
		"project authority":  func(p *Participant) { p.Project.Authority = ProjectExecution },
		"audience":           func(p *Participant) { p.AudienceDigest = AudienceDigest(Audience{Kind: AudienceGroup, ID: "g"}) },
	} {
		t.Run(name, func(t *testing.T) {
			h.addTarget("ws-1", "conv-1", "sess-a", "agent-sess-a")
			h.targets.edit("sess-a", mutate)
			_, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "mm-"+name, "sess-a"))
			mustIs(t, err, ErrTargetMismatch)
		})
	}
	h.addTarget("ws-1", "conv-1", "sess-a", "agent-sess-a")
	h.targets.err = errors.New("machine registry down")
	_, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "dep-1", "sess-a"))
	mustIs(t, err, ErrTargetUnavailable)
	h.targets.err = nil

	// Another principal can not spend the root's budget.
	_, err = h.svc.Admit(h.ctx, identity.Principal{SubjectID: "user-2"}, h.admitReq(root, "intruder", "sess-a"))
	mustIs(t, err, ErrForbidden)
	if got := h.root(root.ID); got.AdmittedCount != 0 || got.ReservedTokens != 0 {
		t.Fatalf("refused admissions changed the root: %+v", got)
	}
	// Model parameters cannot widen anything: a bad input digest is invalid.
	bad := h.admitReq(root, "bad-input", "sess-a")
	bad.InputSHA256 = "not-a-digest"
	_, err = h.svc.Admit(h.ctx, h.principal, bad)
	mustIs(t, err, ErrInvalid)
	h.assertRootConsistent(root.ID)
}

func TestAdmitFailsClosedWithoutEnforcementProof(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")

	h.enf.err = ErrEnforcementUnavailable
	_, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "e-1", "sess-a"))
	mustIs(t, err, ErrEnforcementUnavailable)
	h.enf.err = errors.New("runtime probe failed")
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "e-1", "sess-a"))
	mustIs(t, err, ErrEnforcementUnavailable)
	h.enf.err = nil

	for name, override := range map[string]func(*EnforcementProof){
		"zero proof":           func(p *EnforcementProof) { *p = EnforcementProof{} },
		"deadline not bounded": func(p *EnforcementProof) { p.DeadlineEnforced = false },
		"tokens not bounded":   func(p *EnforcementProof) { p.TokenCapEnforced = false },
		"cost not bounded":     func(p *EnforcementProof) { p.CostCapEnforced = false },
		"other machine":        func(p *EnforcementProof) { p.Target.ID = "env-other" },
		"other currency":       func(p *EnforcementProof) { p.Currency = "CNY" },
		"cap above reserve":    func(p *EnforcementProof) { p.MaxTokens *= 2 },
	} {
		h.enf.override = override
		_, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "e-"+name, "sess-a"))
		if !errors.Is(err, ErrEnforcementUnavailable) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	h.enf.override = nil
	if got := h.root(root.ID); got.AdmittedCount != 0 || got.ReservedTokens != 0 || got.ActiveCount != 0 {
		t.Fatalf("a refused admission must not reserve anything: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_delegations`); n != 0 {
		t.Fatalf("delegations = %d", n)
	}
	h.admit(root, "e-ok", "sess-a")
}

func TestAdmitAuthorityRevocationVersusDependencyFailure(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")

	h.checker.set(AuthorityVerdict{}, errors.New("iam database is down"))
	_, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "r-1", "sess-a"))
	mustIs(t, err, ErrAuthorityDependency)
	if got := h.root(root.ID); got.State != RootActive || got.StopKind != "" {
		t.Fatalf("a dependency failure must not end the root: %+v", got)
	}

	// Inconclusive verdicts and revocations without evidence are not revocation.
	h.checker.set(AuthorityVerdict{}, nil)
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "r-1", "sess-a"))
	mustIs(t, err, ErrAuthorityDependency)
	h.checker.set(AuthorityVerdict{Revoked: true}, nil)
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "r-1", "sess-a"))
	mustIs(t, err, ErrAuthorityDependency)
	if got := h.root(root.ID); got.State != RootActive {
		t.Fatalf("root = %+v", got)
	}

	h.checker.set(AuthorityVerdict{Revoked: true, Evidence: "membership removed"}, nil)
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "r-1", "sess-a"))
	mustIs(t, err, ErrRootNotActive)
	got := h.root(root.ID)
	if got.State != RootCancelled || got.StopKind != StopRevoke || got.StopReason != "membership removed" {
		t.Fatalf("a positive revocation must stop the root: %+v", got)
	}
}

func TestReworkIsBudgetedAndBoundedAndDepthStaysOne(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	first := h.dispatch(root, "task-1", "sess-a")

	rework := h.admitReq(root, "task-1-r1", "sess-a")
	rework.ReworkOf = "task-1"
	_, err := h.svc.Admit(h.ctx, h.principal, rework)
	mustIs(t, err, ErrConflict) // the original is still running

	if _, err := h.svc.Complete(h.ctx, first.ID, first.Fence, evidence(DelegationFailed, "c1", knownUsage(100, 100))); err != nil {
		t.Fatal(err)
	}
	other := h.admitReq(root, "task-1-rx", "sess-b")
	other.ReworkOf = "task-1"
	_, err = h.svc.Admit(h.ctx, h.principal, other)
	mustIs(t, err, ErrTargetMismatch) // rework must go to the same participant

	a := h.admit(root, "task-1-r1", "sess-a") // plain delegation replay is not what we test; use rework
	_ = a
	req := h.admitReq(root, "task-1-r2", "sess-a")
	req.ReworkOf = "task-1"
	got, err := h.svc.Admit(h.ctx, h.principal, req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Delegation.Kind != KindRework || got.Delegation.TaskID != "task-1" || got.Delegation.ReworkOf != "task-1" || got.Delegation.Depth != 1 {
		t.Fatalf("rework = %+v", got.Delegation)
	}
	// It costs budget like any delegation.
	if r := h.root(root.ID); r.AdmittedCount != 3 {
		t.Fatalf("rework must count against the total, got %d", r.AdmittedCount)
	}
	d2, err := h.svc.BeginDispatch(h.ctx, "task-1-r2", got.Delegation.Fence)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Complete(h.ctx, d2.ID, d2.Fence, evidence(DelegationFailed, "c2", knownUsage(100, 100))); err != nil {
		t.Fatal(err)
	}
	third := h.admitReq(root, "task-1-r3", "sess-a")
	third.ReworkOf = "task-1-r2"
	_, err = h.svc.Admit(h.ctx, h.principal, third)
	mustIs(t, err, ErrReworkLimit)
	h.assertRootConsistent(root.ID)
}
