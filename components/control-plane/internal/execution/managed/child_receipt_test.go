package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type childReceiptDispatcher struct {
	create func(context.Context, string, string, ChildTaskSpec) (string, error)
	accept func(context.Context, string, string, ChildTaskSpec) (string, error)
	result func(context.Context, InvocationRecord) (InvocationState, []byte, error)
}

func (d childReceiptDispatcher) CreateChildTask(ctx context.Context, workspaceID, key string, spec ChildTaskSpec) (string, error) {
	return d.create(ctx, workspaceID, key, spec)
}

func (d childReceiptDispatcher) LookupChildTaskAcceptance(ctx context.Context, workspaceID, key string, spec ChildTaskSpec) (string, error) {
	return d.accept(ctx, workspaceID, key, spec)
}

func (d childReceiptDispatcher) LookupChildTaskTerminal(ctx context.Context, inv InvocationRecord) (InvocationState, []byte, error) {
	if d.result == nil {
		return "", nil, nil
	}
	return d.result(ctx, inv)
}

func (childReceiptDispatcher) CancelChildTask(context.Context, string, string, string) error {
	return nil
}

func TestChildReceiptReadAfterChildCompletesBeforeRegistration(t *testing.T) {
	store := NewMemoryStore()
	var o *Orchestrator
	deps := childReceiptDispatcher{
		create: func(ctx context.Context, _, _ string, _ ChildTaskSpec) (string, error) {
			result := make(chan error, 1)
			go func() {
				_, _, err := o.WakeChildTask(ctx, "fast-child", InvocationCompleted, nil)
				result <- err
			}()
			if err := <-result; !errors.Is(err, ErrInvocationNotFound) {
				return "", fmt.Errorf("receipt should arrive before registration: %w", err)
			}
			return "fast-child", nil
		},
		result: func(_ context.Context, inv InvocationRecord) (InvocationState, []byte, error) {
			if inv.WorkspaceID != "workspace" || inv.ChildTaskID != "fast-child" || inv.IdempotencyKey != "managed:workspace:fast:child" {
				t.Fatalf("unscoped receipt read: %+v", inv)
			}
			return InvocationCompleted, []byte(`{"ok":true}`), nil
		},
	}
	o = childReceiptOrchestrator(t, store, deps)
	spec := RunSpec{WorkspaceID: "workspace", RunID: "fast", ClusterID: "test", Domain: DomainAutomation, Nodes: []NodeSpec{{ID: "child", ChildTask: &ChildTaskSpec{}}}}
	if _, err := o.SubmitRun(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	if worked, err := o.ProcessOne(t.Context()); err != nil || !worked {
		t.Fatalf("dispatch = %v, %v", worked, err)
	}
	if got, err := store.GetRun(t.Context(), spec.WorkspaceID, spec.RunID); err != nil || got.State != StateQueued {
		t.Fatalf("parked parent state = %s, %v", got.State, err)
	}
	if worked, err := o.ProcessOne(t.Context()); err != nil || !worked {
		t.Fatalf("resume = %v, %v", worked, err)
	}
	if got, err := store.GetRun(t.Context(), spec.WorkspaceID, spec.RunID); err != nil || got.State != StateCompleted {
		t.Fatalf("parent state = %s, %v", got.State, err)
	}
}

func childReceiptOrchestrator(t *testing.T, store Store, deps childReceiptDispatcher) *Orchestrator {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.URL.Path == "/sandboxes", r.URL.Path == "/sandboxes/sbx", r.URL.Path == "/sandboxes/sbx/connect":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx", TemplateID: "tpl"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "test", DefaultTemplate: "tpl", ClientConfig: e2bclient.Config{APIURL: srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	o, err := NewOrchestrator(Config{Pool: pool, Store: store, LeaseDuration: time.Minute, Blobs: transcriptstore.NewMemoryBlobSink(), ChildDispatcher: deps})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestChildReceiptRecoversAcceptanceLostBeforeInvocationWrite(t *testing.T) {
	store := NewMemoryStore()
	spec := RunSpec{WorkspaceID: "workspace", RunID: "crash", ClusterID: "test", Domain: DomainAutomation, Nodes: []NodeSpec{{ID: "child", Prompt: "original", ChildTask: &ChildTaskSpec{CreatedByUserID: "owner"}}}}
	if _, _, err := store.CreateOrGetRun(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	rec, _, err := store.ClaimNextRun(t.Context(), "physical-worker", time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key := childTaskIdempotencyKey(spec.WorkspaceID, spec.RunID, "child", 1)
	rec.DAGCheckpoint = map[string]dagengine.State{"child": dagengine.Running}
	rec.Result.NodeDispatches = map[string]nodeDispatch{"child": {Attempt: 1, Operation: key, Dispatched: true}}
	dag := newDAGRunProgress(rec)
	o := Orchestrator{cfg: Config{Store: store, ChildDispatcher: childReceiptDispatcher{
		accept: func(_ context.Context, workspaceID, callKey string, spec ChildTaskSpec) (string, error) {
			if workspaceID != "workspace" || callKey != key || spec.Prompt != "original" || spec.CreatedByUserID != "owner" {
				t.Fatalf("incorrect recovery query: %q %q %+v", workspaceID, callKey, spec)
			}
			return "accepted-child", nil
		},
	}}}
	if err := dag.recover(t.Context(), store, spec.Nodes, o.recoverAcceptedChildTask); err != nil {
		t.Fatal(err)
	}
	records, err := store.ListInvocations(t.Context(), spec.WorkspaceID, spec.RunID)
	if err != nil || len(records) != 1 || records[0].ChildTaskID != "accepted-child" || dag.results["child"].State != string(StateWaiting) {
		t.Fatalf("missing reconstructed invocation and wait: invocations=%+v err=%v results=%+v", records, err, dag.results)
	}
}

func TestPostgresChildReceiptSweepRepairsFailureAndRejectsObsoleteWait(t *testing.T) {
	store := openIsolatedPGStore(t)
	ctx := t.Context()
	spec := RunSpec{WorkspaceID: "workspace", RunID: "parent", ClusterID: "test", Domain: DomainAutomation, Nodes: []NodeSpec{{ID: "child"}}}
	_, _, err := store.CreateOrGetRun(ctx, spec)
	mustPGNoErr(t, err, "create parent")
	oldParent, oldInv := parkChildReceiptFixture(t, store, spec, "old-child", 1)
	_, _, err = store.ResumeWaitingRun(ctx, spec.WorkspaceID, spec.RunID, "")
	mustPGNoErr(t, err, "move to next execution")
	parent, invocation := parkChildReceiptFixture(t, store, spec, "failed-child", 2)

	if woke, err := store.settleChildWait(ctx, oldParent, oldInv, InvocationCompleted, nil); err != nil || woke {
		t.Fatalf("old receipt advanced replacement wait: %v %v", woke, err)
	}
	if woke, err := store.settleChildWait(ctx, parent, oldInv, InvocationCompleted, nil); err != nil || woke {
		t.Fatalf("old attempt advanced replacement wait: %v %v", woke, err)
	}
	wake := make(chan struct{}, 2)
	o := Orchestrator{cfg: Config{Store: store, ChildDispatcher: childReceiptDispatcher{
		result: func(_ context.Context, inv InvocationRecord) (InvocationState, []byte, error) {
			if !sameInvocation(inv, invocation) {
				return "", nil, errors.New("queried an obsolete invocation")
			}
			state, payload := ChildTaskTerminalResult(inv.ChildTaskID, "failed", "creation failed")
			return state, payload, nil
		},
	}}, wakeup: wake}
	refs, err := store.listChildWaits(ctx, childWaitCursor{}, childWaitBatch)
	if err != nil || len(refs) != 1 {
		t.Fatalf("persisted wait enumeration = %+v %v", refs, err)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { o.sweepChildWaits(ctx, store, childWaitCursor{}) })
	}
	wg.Wait()
	run, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	if err != nil || run.State != StateQueued || len(wake) != 1 {
		t.Fatalf("parallel recovery queued %d times, state=%s error=%v", len(wake), run.State, err)
	}
	invocations, err := store.ListInvocations(ctx, spec.WorkspaceID, spec.RunID)
	if err != nil || len(invocations) != 2 || invocations[0].State != InvocationPending || invocations[1].State != InvocationFailed {
		t.Fatalf("unexpected persisted receipts: %+v %v", invocations, err)
	}
}

func TestPostgresChildReceiptCannotAdvanceCanceledParent(t *testing.T) {
	store := openIsolatedPGStore(t)
	ctx := t.Context()
	spec := RunSpec{WorkspaceID: "workspace", RunID: "canceled-parent", ClusterID: "test", Domain: DomainAutomation, Nodes: []NodeSpec{{ID: "child"}}}
	_, _, err := store.CreateOrGetRun(ctx, spec)
	mustPGNoErr(t, err, "create parent")
	parent, inv := parkChildReceiptFixture(t, store, spec, "child-after-cancel", 1)
	_, err = store.CancelRun(ctx, spec.WorkspaceID, spec.RunID, "user canceled")
	mustPGNoErr(t, err, "cancel parent")
	if woke, err := store.settleChildWait(ctx, parent, inv, InvocationCompleted, nil); err != nil || woke {
		t.Fatalf("receipt after cancel = %v %v", woke, err)
	}
	invocations, err := store.ListInvocations(ctx, spec.WorkspaceID, spec.RunID)
	if err != nil || len(invocations) != 1 || invocations[0].State != InvocationPending {
		t.Fatalf("canceled parent receipt was changed: %+v %v", invocations, err)
	}
}

func parkChildReceiptFixture(t *testing.T, store *PostgresStore, spec RunSpec, childID string, attempt int) (RunRecord, InvocationRecord) {
	t.Helper()
	ctx := t.Context()
	rec := claimExpectedRunPG(t, store, spec.RunID)
	key := childTaskIdempotencyKey(spec.WorkspaceID, spec.RunID, "child", attempt)
	inv, err := store.RecordInvocation(ctx, InvocationRecord{
		WorkspaceID: spec.WorkspaceID, ParentRunID: spec.RunID, NodeID: "child", Attempt: attempt, IdempotencyKey: key, ChildTaskID: childID,
	})
	mustPGNoErr(t, err, "register child")
	result := NodeResult{NodeID: "child", Attempt: attempt, State: string(StateWaiting), WaitingForChildTasks: true,
		ExternalWait: &automation.ExternalWait{Kind: automation.WaitWorkflowTask, WaitID: key, IdempotencyKey: key, TaskID: childID}}
	mustPGNoErr(t, store.SuspendWaitingRun(ctx, spec.WorkspaceID, spec.RunID, rec.WriterEpoch, SuspendParams{
		SuspendedAt: time.Now(), WaitExpiresAt: time.Now().Add(time.Minute), WaitKind: WaitKindChildTask,
		Result: RunResult{Nodes: map[string]NodeResult{"child": result}, NodeAttempts: map[string]int{"child": attempt}},
	}), "park parent")
	parent, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read persisted wait")
	return parent, inv
}

func TestPostgresChildReceiptMigrationIndexesLegacyWaits(t *testing.T) {
	store := openIsolatedPGStore(t)
	ctx := t.Context()
	_, err := store.query.Exec(ctx, "DROP INDEX managed_runs_child_wait_reconciliation_idx")
	mustPGNoErr(t, err, "simulate pre-upgrade schema")
	_, err = store.query.Exec(ctx, `
INSERT INTO managed_runs (workspace_id, run_id, state, wait_kind, domain, cluster_id)
SELECT 'old-workspace', 'run-' || to_char(i, 'FM00000'),
       CASE WHEN i <= 65 THEN 'waiting' ELSE 'completed' END,
       CASE WHEN i <= 65 THEN 'child_task' ELSE '' END, 'automation', 'test'
FROM generate_series(1, 12000) s(i)`)
	mustPGNoErr(t, err, "seed historical runs and legacy waits with no deadline")
	_, err = store.query.Exec(ctx, `
INSERT INTO managed_run_invocations (workspace_id, parent_run_id, node_id, attempt, idempotency_key, child_task_id, state)
SELECT workspace_id, run_id, 'child', 1, 'key-' || run_id, 'child-' || run_id, 'pending'
FROM managed_runs`)
	mustPGNoErr(t, err, "seed old invocation records")
	mustPGNoErr(t, store.Migrate(ctx), "apply upgrade")
	mustPGNoErr(t, store.Migrate(ctx), "reapply upgrade")
	_, err = store.query.Exec(ctx, "ANALYZE managed_runs, managed_run_invocations")
	mustPGNoErr(t, err, "analyze synthetic migration fixture")

	cursor := childWaitCursor{}
	count := 0
	for _, want := range []int{32, 32, 1} {
		refs, err := store.listChildWaits(ctx, cursor, childWaitBatch)
		if err != nil || len(refs) != want {
			t.Fatalf("legacy wait page = %d %v, want %d", len(refs), err, want)
		}
		cursor = refs[len(refs)-1]
		count += len(refs)
	}
	if count != 65 {
		t.Fatalf("found %d legacy waits", count)
	}

	rows, err := store.query.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+listChildWaitsSQL, "", "", childWaitBatch)
	mustPGNoErr(t, err, "get child wait sweep query plan")
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		mustPGNoErr(t, rows.Scan(&line), "read query plan")
		plan = append(plan, line)
	}
	mustPGNoErr(t, rows.Err(), "iterate query plan")
	explain := strings.Join(plan, "\n")
	if !strings.Contains(explain, "Index Only Scan using managed_runs_child_wait_reconciliation_idx") &&
		!strings.Contains(explain, "Index Scan using managed_runs_child_wait_reconciliation_idx") {
		t.Fatalf("child wait reconciliation did not use its partial index:\n%s", explain)
	}
	if !strings.Contains(explain, "managed_run_invocations_parent_idx") {
		t.Fatalf("child wait reconciliation did not use the parent invocation index:\n%s", explain)
	}
	t.Logf("child wait reconciliation query plan:\n%s", explain)
}

type failingChildInvocationStore struct {
	*MemoryStore
	attempts atomic.Int32
	failures int32
	err      error
}

func (s *failingChildInvocationStore) RecordInvocation(ctx context.Context, inv InvocationRecord) (InvocationRecord, error) {
	if err := ctx.Err(); err != nil {
		return InvocationRecord{}, err
	}
	if s.attempts.Add(1) <= s.failures {
		return InvocationRecord{}, s.err
	}
	return s.MemoryStore.RecordInvocation(ctx, inv)
}

func TestChildReceiptRetriesUnconfirmedDispatch(t *testing.T) {
	for _, test := range []struct {
		name              string
		acceptanceUnknown bool
	}{
		{name: "failed invocation write"},
		{name: "ambiguous acceptance commit", acceptanceUnknown: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			testChildReceiptRetriesUnconfirmedDispatch(t, test.acceptanceUnknown)
		})
	}
}

func testChildReceiptRetriesUnconfirmedDispatch(t *testing.T, acceptanceUnknown bool) {
	ctx := t.Context()
	dbErr := errors.New("database write unavailable")
	store := &failingChildInvocationStore{MemoryStore: NewMemoryStore(), err: dbErr, failures: 2}
	if acceptanceUnknown {
		store.failures--
	}
	spec := RunSpec{WorkspaceID: "workspace", RunID: "retry-accepted", ClusterID: "test", Domain: DomainAutomation,
		Nodes: []NodeSpec{{ID: "child", Prompt: "original", ChildTask: &ChildTaskSpec{CreatedByUserID: "owner"}}}}
	key := childTaskIdempotencyKey(spec.WorkspaceID, spec.RunID, "child", 1)
	var creates, lookups atomic.Int32
	deps := childReceiptDispatcher{
		create: func(context.Context, string, string, ChildTaskSpec) (string, error) {
			creates.Add(1)
			if acceptanceUnknown {
				return "", errors.Join(ErrChildTaskAcceptanceUnknown, dbErr)
			}
			return "accepted", nil
		},
		accept: func(_ context.Context, workspace, operation string, intent ChildTaskSpec) (string, error) {
			lookups.Add(1)
			if workspace != spec.WorkspaceID || operation != key || intent.Prompt != "original" || intent.CreatedByUserID != "owner" {
				return "", fmt.Errorf("unexpected recovery scope %q %q %+v", workspace, operation, intent)
			}
			return "accepted", nil
		},
		result: func(context.Context, InvocationRecord) (InvocationState, []byte, error) { return "", nil, nil },
	}
	o := childReceiptOrchestrator(t, store, deps)
	if _, err := o.SubmitRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if worked, err := o.ProcessOne(ctx); !worked || !errors.Is(err, dbErr) || !errors.Is(err, errDAGDependencyUnavailable) || ctx.Err() != nil {
		t.Fatalf("dispatched child with unconfirmed outcome = %v, %v, ctx=%v", worked, err, ctx.Err())
	}
	first := assertRetryableChildDispatch(t, store, spec, key)
	firstReplacement := childReceiptOrchestrator(t, store, deps)
	if err := claimAndExecuteChildReplacement(t, firstReplacement, store, first, "replacement-first"); !errors.Is(err, dbErr) || !errors.Is(err, errDAGDependencyUnavailable) {
		t.Fatalf("unavailable receipt store during first recovery = %v", err)
	}
	second := assertRetryableChildDispatch(t, store, spec, key)
	secondReplacement := childReceiptOrchestrator(t, store, deps)
	if err := claimAndExecuteChildReplacement(t, secondReplacement, store, second, "replacement-second"); err != nil {
		t.Fatal(err)
	}
	parent, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	if err != nil || parent.State != StateWaiting {
		t.Fatalf("restored parent state = %s, %v", parent.State, err)
	}
	if _, woke, err := secondReplacement.WakeChildTask(ctx, "accepted", InvocationCompleted, nil); err != nil || !woke {
		t.Fatalf("wake recovered parent = %v, %v", woke, err)
	}
	if worked, err := secondReplacement.ProcessOne(ctx); err != nil || !worked {
		t.Fatalf("complete parent = %v, %v", worked, err)
	}
	parent, err = store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	if err != nil || parent.State != StateCompleted || creates.Load() != 1 || lookups.Load() != 2 || store.attempts.Load() != store.failures+1 {
		t.Fatalf("settled state = %s, cause = %v, create calls = %d, reads = %d, writes = %d", parent.State, err, creates.Load(), lookups.Load(), store.attempts.Load())
	}
}

func assertRetryableChildDispatch(t *testing.T, store Store, spec RunSpec, operation string) RunRecord {
	t.Helper()
	parent, err := store.GetRun(t.Context(), spec.WorkspaceID, spec.RunID)
	if err != nil || parent.State != StateRunning || parent.LeaseUntil == nil || parent.Result.Nodes["child"].State != "" {
		t.Fatalf("retryable parent state = %s, nodes = %+v, err = %v", parent.State, parent.Result.Nodes, err)
	}
	dispatch := parent.Result.NodeDispatches["child"]
	if !dispatch.Dispatched || dispatch.Operation != operation || dispatch.Attempt != 1 || parent.DAGCheckpoint["child"] != dagengine.Running {
		t.Fatalf("child dispatch evidence was not retained: %+v, %v", dispatch, parent.DAGCheckpoint)
	}
	return parent
}

func claimAndExecuteChildReplacement(t *testing.T, o *Orchestrator, store Store, previous RunRecord, worker string) error {
	t.Helper()
	rec, ok, err := store.ClaimNextRun(t.Context(), worker, time.Minute, previous.LeaseUntil.Add(time.Second))
	if err != nil || !ok {
		t.Fatalf("claim for %s = %v, %v", worker, ok, err)
	}
	return o.executeClaimed(t.Context(), rec)
}

func TestChildReceiptCreateErrorRemainsTerminal(t *testing.T) {
	ctx := t.Context()
	store := NewMemoryStore()
	rejected := errors.New("child task creation rejected before acceptance")
	o := childReceiptOrchestrator(t, store, childReceiptDispatcher{
		create: func(context.Context, string, string, ChildTaskSpec) (string, error) { return "", rejected },
	})
	spec := RunSpec{WorkspaceID: "workspace", RunID: "rejected", ClusterID: "test", Domain: DomainAutomation,
		Nodes: []NodeSpec{{ID: "child", ChildTask: &ChildTaskSpec{}}}}
	if _, err := o.SubmitRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if worked, err := o.ProcessOne(ctx); !worked || err == nil || err.Error() != rejected.Error() {
		t.Fatalf("create without acceptance = %v, %v", worked, err)
	}
	parent, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	if err != nil || parent.State != StateFailed || len(parent.Result.NodeDispatches) != 0 || parent.Result.Nodes["child"].Error != rejected.Error() {
		t.Fatalf("rejected child should settle parent with original failure: %+v, %v", parent, err)
	}
}

type observingChildParkStore struct {
	Store
	childWaitStore
	onInvocation func(context.Context, InvocationRecord) error
}

func (s observingChildParkStore) RecordInvocation(ctx context.Context, inv InvocationRecord) (InvocationRecord, error) {
	stored, err := s.Store.RecordInvocation(ctx, inv)
	if err != nil {
		return InvocationRecord{}, err
	}
	return stored, s.onInvocation(ctx, stored)
}

func TestChildReceiptLegacySecondParkChecksCurrentInvocation(t *testing.T) {
	for _, backend := range []string{"memory", "postgres"} {
		for _, beforePark := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/early=%v", backend, beforePark), func(t *testing.T) {
				var store Store = NewMemoryStore()
				if backend == "postgres" {
					store = openIsolatedPGStore(t)
				}
				testLegacySecondParkChildReceipt(t, store, beforePark)
			})
		}
	}
}

func testLegacySecondParkChildReceipt(t *testing.T, store Store, beforePark bool) {
	ctx := t.Context()
	spec := RunSpec{WorkspaceID: "workspace", RunID: "legacy-park", ClusterID: "test", Domain: DomainAutomation,
		Nodes: []NodeSpec{{ID: "child"}}}
	_, _, err := store.CreateOrGetRun(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	var o *Orchestrator
	wrapped := observingChildParkStore{Store: store, childWaitStore: store.(childWaitStore), onInvocation: func(ctx context.Context, inv InvocationRecord) error {
		if !beforePark || inv.IdempotencyKey != "current-key" {
			return nil
		}
		_, woke, err := o.WakeChildTask(ctx, inv.ChildTaskID, InvocationCompleted, nil)
		if err != nil {
			return fmt.Errorf("deliver early child receipt: %w", err)
		}
		if woke {
			return errors.New("early receipt woke running parent")
		}
		return nil
	}}
	o = childReceiptOrchestrator(t, wrapped, childReceiptDispatcher{})
	parkLegacyChild := func(key, childID string) {
		t.Helper()
		rec, ok, err := store.ClaimNextRun(ctx, "worker", time.Minute, time.Now())
		if err != nil || !ok {
			t.Fatalf("claim = %t, %v", ok, err)
		}
		if _, err := o.ParkForChildTask(ctx, rec, "child", 1, key, childID, map[string]dagengine.State{"child": dagengine.Succeeded}); err != nil {
			t.Fatal(err)
		}
	}
	parkLegacyChild("obsolete-key", "obsolete-child")
	if _, woke, err := store.ResumeWaitingRun(ctx, spec.WorkspaceID, spec.RunID, "replace wait"); err != nil || !woke {
		t.Fatalf("resume first wait = %t, %v", woke, err)
	}
	parkLegacyChild("current-key", "current-child")
	parent, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	if err != nil || parent.WaitRevision != 2 || parent.Result.ChildWait == nil || parent.Result.ChildWait.Revision != parent.WaitRevision ||
		parent.Result.ChildWait.IdempotencyKey != "current-key" || parent.WaitExpiresAt != nil || len(parent.Result.Nodes) != 0 {
		t.Fatalf("current wait evidence = %+v, deadline = %v, nodes = %+v, error = %v", parent.Result.ChildWait, parent.WaitExpiresAt, parent.Result.Nodes, err)
	}
	wantState := StateWaiting
	if beforePark {
		wantState = StateQueued
	}
	if parent.State != wantState {
		t.Fatalf("second park state = %s, want %s", parent.State, wantState)
	}
	if _, woke, err := o.WakeChildTask(ctx, "obsolete-child", InvocationCompleted, nil); err != nil || woke {
		t.Fatalf("obsolete receipt advanced current wait: %t, %v", woke, err)
	}
	if beforePark {
		return
	}
	if _, woke, err := o.WakeChildTask(ctx, "current-child", InvocationCompleted, nil); err != nil || !woke {
		t.Fatalf("matching receipt did not advance current wait: %t, %v", woke, err)
	}
}
