package interaction

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func operationStore(t *testing.T) (context.Context, *PostgresStore) {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store, err := NewPostgresStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, store
}
func testIntent() Intent {
	return Intent{Scope: Scope{"ws-a", "user-a"}, IdempotencyKey: "intent-a", ItemID: "item-a", RequestVersion: "approval-a:1", ActionID: "task.approval.approve", Inputs: map[string]string{"reason": "已核对"}}
}
func preparedOperation(t *testing.T, i Intent) Operation {
	t.Helper()
	f, err := intentFingerprint("task", i)
	if err != nil {
		t.Fatal(err)
	}
	return Operation{Intent: i, SourceKind: "task", Fingerprint: f, CanonicalVersion: 1, PreparedAction: PreparedAction{SchemaVersion: 1, Payload: json.RawMessage(`{"approvalId":"approval-a","generation":1}`)}}
}
func acceptOperation(t *testing.T, ctx context.Context, s *PostgresStore, i Intent) Operation {
	t.Helper()
	op, err := s.Accept(ctx, preparedOperation(t, i))
	if err != nil {
		t.Fatal(err)
	}
	return op
}
func forceAvailable(t *testing.T, ctx context.Context, s *PostgresStore, id string) {
	t.Helper()
	_, err := s.pool.Exec(ctx, `UPDATE interaction_operations SET available_at=now()-interval '1 second',lease_until=CASE WHEN lease_until IS NULL THEN NULL ELSE now()-interval '1 second' END WHERE id=$1`, id)
	if err != nil {
		t.Fatal(err)
	}
}
func approved() Resolution {
	return Resolution{State: Confirmed, Outcome: json.RawMessage(`{"decision":"approve"}`)}
}

func TestPostgresConcurrentAcceptanceAndPrivateLookup(t *testing.T) {
	ctx, s := operationStore(t)
	var wg sync.WaitGroup
	results := make(chan Operation, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			op, err := s.Accept(ctx, preparedOperation(t, testIntent()))
			if err != nil {
				t.Error(err)
				return
			}
			results <- op
		}()
	}
	wg.Wait()
	close(results)
	var first Operation
	for op := range results {
		if first.ID == "" {
			first = op
		}
		if op.ID != first.ID || op.SourceCommandKey != first.SourceCommandKey {
			t.Fatal("duplicate intents")
		}
	}
	if first.ID == "" || first.SourceCommandKey == "" || first.State != Accepted {
		t.Fatal("missing acceptance")
	}
	for _, scope := range []Scope{{"ws-b", "user-a"}, {"ws-a", "user-b"}} {
		if _, err := s.Get(ctx, scope, first.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("cross-scope receipt", err)
		}
		if _, err := s.Lookup(ctx, scope, first.IdempotencyKey); !errors.Is(err, ErrNotFound) {
			t.Fatal("cross-scope key", err)
		}
	}
	for _, change := range []func(*Intent){func(i *Intent) { i.ItemID = "item-b" }, func(i *Intent) { i.RequestVersion = "v2" }, func(i *Intent) { i.ActionID = "reject" }, func(i *Intent) { i.Inputs = map[string]string{"reason": "different"} }} {
		i := testIntent()
		change(&i)
		if _, err := s.Accept(ctx, preparedOperation(t, i)); !errors.Is(err, ErrConflict) {
			t.Fatal("changed intent", err)
		}
	}
	other := testIntent()
	other.ActorUserID = "user-b"
	if op := acceptOperation(t, ctx, s, other); op.ID == first.ID {
		t.Fatal("actor intent collapsed")
	}
}
func TestPostgresClaimFencesExpiredWorkerAndPersistsDispatch(t *testing.T) {
	ctx, s := operationStore(t)
	original := acceptOperation(t, ctx, s, testIntent())
	var wg sync.WaitGroup
	leases := make(chan Operation, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			op, err := s.Claim(ctx, time.Minute)
			if err == nil {
				leases <- op
			} else if !errors.Is(err, ErrNotFound) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	close(leases)
	var lease Operation
	count := 0
	for op := range leases {
		lease = op
		count++
	}
	if count != 1 || lease.ID != original.ID {
		t.Fatalf("claims=%d", count)
	}
	sent, err := s.MarkDispatched(ctx, lease)
	if err != nil {
		t.Fatal(err)
	}
	forceAvailable(t, ctx, s, sent.ID)
	replacement, err := s.Claim(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if replacement.DispatchPhase != MayHaveBeenSent || replacement.State != Reconciling || replacement.SourceCommandKey != original.SourceCommandKey || replacement.LeaseToken == sent.LeaseToken {
		t.Fatal("bad recovery")
	}
	if err = s.Finish(ctx, sent, approved()); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("old worker completed", err)
	}
	if err = s.Defer(ctx, sent, "late", time.Second); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("old worker retried", err)
	}
	if _, err = s.MarkDispatched(ctx, sent); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("old worker dispatched", err)
	}
	if err = s.Finish(ctx, replacement, approved()); err != nil {
		t.Fatal(err)
	}
	stored, err := s.Get(ctx, original.Scope, original.ID)
	if err != nil || stored.State != Confirmed || stored.ResolvedAt == nil || stored.LeaseToken != "" {
		t.Fatalf("receipt=%+v err=%v", stored, err)
	}
	if _, err = s.Claim(ctx, time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatal("terminal reclaimed", err)
	}
}

type sourceProbe struct {
	prepares, authorizations, applies, lookups int
	prepareErr, authErr, applyErr, lookupErr   error
	result                                     Resolution
	found                                      LookupResult
	commandKeys                                []string
}

func (p *sourceProbe) Prepare(context.Context, Intent) (PreparedAction, error) {
	p.prepares++
	return PreparedAction{SchemaVersion: 1, Payload: json.RawMessage(`{"approvalId":"approval-a","generation":1}`)}, p.prepareErr
}
func (p *sourceProbe) Authorize(context.Context, Operation) error {
	p.authorizations++
	return p.authErr
}
func (p *sourceProbe) Apply(_ context.Context, op Operation) (Resolution, error) {
	p.applies++
	p.commandKeys = append(p.commandKeys, op.SourceCommandKey)
	return p.result, p.applyErr
}
func (p *sourceProbe) Lookup(_ context.Context, op Operation) (LookupResult, error) {
	p.lookups++
	p.commandKeys = append(p.commandKeys, op.SourceCommandKey)
	return p.found, p.lookupErr
}
func serviceFor(t *testing.T, s Store, p Source) *Service {
	t.Helper()
	v, err := NewService(s, map[string]Source{"task": p}, func(context.Context, Scope) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func process(t *testing.T, ctx context.Context, s *Service) {
	t.Helper()
	worked, err := s.ProcessOne(ctx)
	if err != nil || !worked {
		t.Fatalf("worked=%v err=%v", worked, err)
	}
}

func TestPostgresLostApplyResponseOnlyLooksUpOriginalCommand(t *testing.T) {
	ctx, store := operationStore(t)
	probe := &sourceProbe{applyErr: context.DeadlineExceeded}
	service := serviceFor(t, store, probe)
	receipt, err := service.Submit(ctx, "task", testIntent())
	if err != nil {
		t.Fatal(err)
	}
	process(t, ctx, service)
	pending, err := service.Get(ctx, testIntent().Scope, receipt.OperationID)
	if err != nil || pending.State != Reconciling {
		t.Fatal("lost response must reconcile", err)
	}
	probe.found = LookupResult{State: OutcomeConfirmed, Resolution: Resolution{State: Confirmed, Outcome: json.RawMessage(`{"decision":"timeout","generation":1}`)}}
	forceAvailable(t, ctx, store, receipt.OperationID)
	process(t, ctx, service)
	final, err := service.Lookup(ctx, testIntent().Scope, testIntent().IdempotencyKey)
	var outcome struct{ Decision string }
	if json.Unmarshal(final.DomainOutcome, &outcome) != nil || err != nil || final.State != Confirmed || outcome.Decision != "timeout" {
		t.Fatalf("final=%+v err=%v", final, err)
	}
	if probe.applies != 1 || probe.lookups != 1 || len(probe.commandKeys) != 2 || probe.commandKeys[0] != probe.commandKeys[1] {
		t.Fatalf("unsafe retry %+v", probe)
	}
	probe.prepareErr = ErrNotFound
	replay, err := service.Submit(ctx, "task", testIntent())
	if err != nil || replay.OperationID != receipt.OperationID || probe.prepares != 1 {
		t.Fatal("replay lost result", err)
	}
	different := testIntent()
	different.ActionID = "reject"
	if _, err = service.Submit(ctx, "task", different); !errors.Is(err, ErrConflict) {
		t.Fatal("changed intent", err)
	}
}
func TestPostgresUnknownNotFoundAndAuthorizationNeverInventFailure(t *testing.T) {
	for _, test := range []struct {
		name      string
		found     LookupResult
		revoke    bool
		wantApply int
	}{
		{"unknown even with replay flag", LookupResult{State: OutcomeUnknown, ReplaySafe: true}, false, 0},
		{"not found is not unsent", LookupResult{State: OutcomeNotFound}, false, 0},
		{"processing", LookupResult{State: OutcomeProcessing}, false, 0},
		{"proved safe same key", LookupResult{State: OutcomeNotFound, ReplaySafe: true}, false, 1},
		{"revoked after dispatch", LookupResult{State: OutcomeNotFound, ReplaySafe: true}, true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, store := operationStore(t)
			original := acceptOperation(t, ctx, store, testIntent())
			lease, err := store.Claim(ctx, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.MarkDispatched(ctx, lease); err != nil {
				t.Fatal(err)
			}
			forceAvailable(t, ctx, store, original.ID)
			probe := &sourceProbe{found: test.found, result: approved()}
			if test.revoke {
				probe.authErr = ErrForbidden
			}
			service := serviceFor(t, store, probe)
			process(t, ctx, service)
			final, err := store.Get(ctx, original.Scope, original.ID)
			if err != nil {
				t.Fatal(err)
			}
			expected := Reconciling
			if test.wantApply > 0 {
				expected = Confirmed
			}
			if probe.applies != test.wantApply || probe.lookups != 1 || final.State != expected {
				t.Fatalf("applies=%d lookups=%d state=%s", probe.applies, probe.lookups, final.State)
			}
		})
	}
}
func TestPostgresFirstDispatchDoesNotRequireLookup(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "allowed", true: "revoked"}[revoked], func(t *testing.T) {
			ctx, store := operationStore(t)
			probe := &sourceProbe{lookupErr: ErrUnavailable, result: Resolution{State: Confirmed, Outcome: json.RawMessage(`{"decision":"reject"}`)}}
			if revoked {
				probe.authErr = ErrForbidden
			}
			service := serviceFor(t, store, probe)
			receipt, err := service.Submit(ctx, "task", testIntent())
			if err != nil {
				t.Fatal(err)
			}
			process(t, ctx, service)
			final, err := service.Get(ctx, testIntent().Scope, receipt.OperationID)
			if err != nil {
				t.Fatal(err)
			}
			state, applies := Confirmed, 1
			if revoked {
				state, applies = Rejected, 0
			}
			if final.State != state || probe.applies != applies || probe.lookups != 0 {
				t.Fatalf("state=%s probe=%+v", final.State, probe)
			}
		})
	}
}
func TestPostgresCrashBeforeDispatchAndMissingSource(t *testing.T) {
	ctx, store := operationStore(t)
	original := acceptOperation(t, ctx, store, testIntent())
	if _, err := store.Claim(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	forceAvailable(t, ctx, store, original.ID)
	probe := &sourceProbe{result: approved()}
	service := serviceFor(t, store, probe)
	process(t, ctx, service)
	if probe.applies != 1 || probe.lookups != 0 {
		t.Fatal("unsent recovery")
	}
	next := testIntent()
	next.IdempotencyKey = "next"
	op := preparedOperation(t, next)
	op.SourceKind = "future"
	op.Fingerprint, _ = intentFingerprint(op.SourceKind, next)
	stored, err := store.Accept(ctx, op)
	if err != nil {
		t.Fatal(err)
	}
	process(t, ctx, service)
	got, err := store.Get(ctx, stored.Scope, stored.ID)
	if err != nil || got.State != Accepted || got.FailureCode != "source_unavailable" {
		t.Fatalf("unknown source %+v %v", got, err)
	}
}

// prepareRaceSource 控制首次查找未命中后另一提交已经完成受理的交错。
type prepareRaceSource struct {
	Source
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (s *prepareRaceSource) Prepare(ctx context.Context, _ Intent) (PreparedAction, error) {
	if s.calls.Add(1) == 1 {
		close(s.entered)
		select {
		case <-s.release:
			return PreparedAction{}, ErrNotFound
		case <-ctx.Done():
			return PreparedAction{}, ctx.Err()
		}
	}
	return PreparedAction{SchemaVersion: 1, Payload: json.RawMessage(`{"approvalId":"approval-a"}`)}, nil
}
func TestPostgresSubmitFindsConcurrentReceiptAfterSourceChanges(t *testing.T) {
	ctx, store := operationStore(t)
	source := &prepareRaceSource{entered: make(chan struct{}), release: make(chan struct{})}
	service := serviceFor(t, store, source)
	type result struct {
		receipt Receipt
		err     error
	}
	first := make(chan result, 1)
	go func() { r, err := service.Submit(ctx, "task", testIntent()); first <- result{r, err} }()
	<-source.entered
	winner, err := service.Submit(ctx, "task", testIntent())
	close(source.release)
	if err != nil {
		t.Fatal(err)
	}
	delayed := <-first
	if delayed.err != nil || delayed.receipt.OperationID != winner.OperationID {
		t.Fatalf("lost concurrent receipt: %+v", delayed)
	}
}
func TestPostgresNullIsNeverSourceEvidence(t *testing.T) {
	ctx, store := operationStore(t)
	op := preparedOperation(t, testIntent())
	op.Payload = json.RawMessage(" \nnull\t ")
	if _, err := store.Accept(ctx, op); !errors.Is(err, ErrInvalid) {
		t.Fatalf("null preparation: %v", err)
	}
	accepted := acceptOperation(t, ctx, store, testIntent())
	lease, err := store.Claim(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := store.MarkDispatched(ctx, lease)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Finish(ctx, sent, Resolution{State: Confirmed, Outcome: json.RawMessage(" null ")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("null confirmation: %v", err)
	}
	_, err = store.pool.Exec(ctx, `UPDATE interaction_operations SET state='confirmed',outcome='null'::jsonb,resolved_at=now() WHERE id=$1`, accepted.ID)
	if err == nil {
		t.Fatal("database accepted JSON null as evidence")
	}
}

type reconcilingSource struct {
	sourceProbe
	repairs   int
	repairErr error
}

func (p *reconcilingSource) ReconcileResult(context.Context, Operation, Resolution) error {
	p.repairs++
	return p.repairErr
}
func TestPostgresConfirmedResultRepairsLocalStateWithoutReapplying(t *testing.T) {
	ctx, store := operationStore(t)
	probe := &reconcilingSource{sourceProbe: sourceProbe{result: approved(), found: LookupResult{State: OutcomeConfirmed, Resolution: approved()}}, repairErr: ErrUnavailable}
	service := serviceFor(t, store, probe)
	receipt, err := service.Submit(ctx, "task", testIntent())
	if err != nil {
		t.Fatal(err)
	}
	process(t, ctx, service)
	forceAvailable(t, ctx, store, receipt.OperationID)
	process(t, ctx, service)
	pending, err := service.Get(ctx, testIntent().Scope, receipt.OperationID)
	if err != nil || pending.State != Reconciling {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	probe.repairErr = nil
	forceAvailable(t, ctx, store, receipt.OperationID)
	process(t, ctx, service)
	result, err := service.Get(ctx, testIntent().Scope, receipt.OperationID)
	if err != nil || result.State != Confirmed || probe.applies != 1 || probe.lookups != 2 || probe.repairs != 3 {
		t.Fatalf("result=%+v probe=%+v err=%v", result, probe, err)
	}
}
