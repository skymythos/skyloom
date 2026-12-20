package collaborationrun

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSupervisorExpiredEnforcementCannotDispatch(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("supervisor-expiry", "turn-1")
	h.enf.override = func(p *EnforcementProof) {
		now, err := h.repo.Now(h.ctx)
		if err != nil {
			t.Fatal(err)
		}
		p.ExpiresAt = now.Add(time.Second)
	}
	a := h.admit(root, "supervisor-expired-proof", "sess-a")
	h.clock.Advance(2 * time.Second)
	if _, err := h.svc.BeginDispatch(h.ctx, a.Delegation.ID, a.Delegation.Fence); err == nil {
		t.Fatal("expired enforcement proof still authorizes Start")
	}
	if got := h.delegation(a.Delegation.ID); got.State == DelegationDispatching {
		t.Fatal("expired proof persisted dispatching")
	}
}

func TestSupervisorRemoteErrorNeverPersistsSecret(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("supervisor-error", "turn-1")
	d := h.dispatch(root, "supervisor-error-delegation", "sess-a")
	h.clock.Advance(testLease + time.Second)
	const sentinel = "fixture-secret-should-never-persist"
	control := &fakeControl{caps: ExecutionCapabilities{CanLookup: true}, observe: func(ExecutionRef) (ExecutionObservation, error) {
		return ExecutionObservation{}, errors.New("remote reply token=" + sentinel)
	}}
	r, err := NewReconciler(ReconcilerConfig{Repository: h.repo, Control: control, Submitter: &fakeSubmitter{}, Checker: h.checker, Owner: "supervisor", LeaseTTL: testLease, PollInterval: time.Second, AuthorityInterval: time.Second, BatchSize: 8})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.RunOnce(h.ctx); err != nil {
		t.Fatal(err)
	}
	got := h.delegation(d.ID)
	if strings.Contains(got.LastError, sentinel) {
		t.Fatal("remote error secret persisted in delegation.last_error")
	}
}

type supervisorStopAfterClaim struct {
	Repository
	after func()
}

func (s supervisorStopAfterClaim) ClaimContinuations(ctx context.Context, owner string, ttl time.Duration, limit int) ([]ContinuationClaim, error) {
	claims, err := s.Repository.ClaimContinuations(ctx, owner, ttl, limit)
	if err == nil && len(claims) > 0 {
		s.after()
	}
	return claims, err
}
func TestSupervisorCancelledContinuationCannotSubmit(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("supervisor-continuation", "turn-1")
	d := h.dispatch(root, "supervisor-continuation-delegation", "sess-a")
	if _, err := h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "supervisor-completion", knownUsage(20, 20))); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.RegisterContinuation(h.ctx, h.principal, root.ID, "supervisor-continuation-batch", []string{d.ID}); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(testLease + time.Second)
	submit := &fakeSubmitter{}
	repo := supervisorStopAfterClaim{Repository: h.repo, after: func() {
		if _, _, err := h.repo.RequestStop(h.ctx, root.ID, StopCancel, "user_cancelled"); err != nil {
			t.Fatal(err)
		}
	}}
	r, err := NewReconciler(ReconcilerConfig{Repository: repo, Control: &fakeControl{}, Submitter: submit, Checker: h.checker, Owner: "supervisor", LeaseTTL: testLease, PollInterval: time.Second, AuthorityInterval: time.Second, BatchSize: 8})
	if err != nil {
		t.Fatal(err)
	}
	report := Report{}
	r.recoverContinuations(h.ctx, &report)
	if n := len(submit.submitted()); n != 0 {
		t.Fatalf("root cancelled after claim, but %d new continuations submitted", n)
	}
}
