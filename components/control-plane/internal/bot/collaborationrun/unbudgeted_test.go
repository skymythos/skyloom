package collaborationrun

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestUnbudgetedRootNeedsNoPolicyOrEnforcementAndPreservesLifecycle(t *testing.T) {
	h := newHarness(t)
	var err error
	h.svc, err = New(Config{Repository: h.repo, Authority: h.auth, Targets: h.targets, Checker: h.checker, BudgetMode: BudgetNone, ProofMaxAge: time.Minute, LeaseTTL: testLease, Owner: "unbudgeted-test"})
	if err != nil {
		t.Fatal(err)
	}
	root := h.openRootIn("without-policy", "conv-local", "human-turn", "sess-a", "sess-b")
	if root.Limits != UnbudgetedLimits() || !root.DeadlineAt.IsZero() {
		t.Fatalf("unexpected budget: %+v", root.Limits)
	}
	// 超过旧默认根 TTL、次数和 continuation 数，仍保留同一根；无需供应商提供成本证明。
	h.clock.Advance(8 * 24 * time.Hour)
	if due, err := h.repo.DueRoots(h.ctx, 100); err != nil || len(due) != 0 {
		t.Fatalf("unbudgeted root expired: %v %v", due, err)
	}
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("task-%d", i)
		d := h.dispatch(root, id, "sess-a")
		if d.ReservedTokens != 0 || d.ReservedCostMicros != 0 || d.Enforcement.Contract != "" {
			t.Fatal("fabricated reservation or enforcement")
		}
		usage := Usage{}
		if i == 1 {
			usage = Usage{TokensKnown: true, Tokens: 1234, CostKnown: true, CostMicros: 5678, Currency: "EUR"}
		}
		completed, err := h.svc.Complete(h.ctx, id, d.Fence, evidence(DelegationSucceeded, "done-"+id, usage))
		if err != nil || completed.Root.AdmissionBlocked || completed.Root.ActiveCount != 0 {
			t.Fatalf("completion: %+v %v", completed.Root, err)
		}
		ticket, err := h.svc.RegisterContinuation(h.ctx, h.principal, root.ID, "batch-"+id, []string{id})
		if err != nil || !ticket.Claimed {
			t.Fatalf("continuation: %+v %v", ticket, err)
		}
		if _, err = h.svc.BeginDispatch(h.ctx, id, d.Fence); !errors.Is(err, ErrAlreadyDispatched) {
			t.Fatalf("replay started again: %v", err)
		}
	}
	if n := h.count(`SELECT count(*) FROM collaboration_window_usage`); n != 0 {
		t.Fatalf("shared window written: %d", n)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_delegations WHERE reported_tokens=1234 AND reported_cost_micros=5678 AND reported_currency='EUR'`); n != 1 {
		t.Fatalf("raw usage lost: %d", n)
	}
	request := h.admitReq(root, "recursive", "sess-b")
	request.CoordinatorID = "agent-sess-a"
	if _, err = h.svc.Admit(h.ctx, h.principal, request); !errors.Is(err, ErrDepthExceeded) {
		t.Fatalf("child recursion accepted: %v", err)
	}
	if _, err = h.svc.CancelRoot(h.ctx, h.principal, root.ID, "human cancelled"); err != nil {
		t.Fatal(err)
	}
	if _, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "late", "sess-b")); !errors.Is(err, ErrRootNotActive) {
		t.Fatalf("cancel admitted new work: %v", err)
	}
}

func TestNoBudgetCannotCarryHiddenCaps(t *testing.T) {
	limits := UnbudgetedLimits()
	if err := limits.Validate(); err != nil {
		t.Fatal(err)
	}
	limits.MaxTotalTokens = 999
	if err := limits.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatal("hidden cap accepted")
	}
	limits = Limits{}
	if err := limits.Validate(); err == nil {
		t.Fatal("zero hard budget silently became unlimited")
	}
}
