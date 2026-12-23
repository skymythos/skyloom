package managed

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type checkpointTakeoverStore struct {
	Store
	takeover func(Checkpoint)
}

func (s *checkpointTakeoverStore) SaveCheckpoint(ctx context.Context, workspaceID, runID string, epoch uint64, cp Checkpoint) error {
	if err := s.Store.SaveCheckpoint(ctx, workspaceID, runID, epoch, cp); err != nil {
		return err
	}
	if s.takeover != nil && (cp.DAGState["a"] == dagengine.Succeeded || cp.DAGState["a"] == dagengine.Failed) {
		takeover := s.takeover
		s.takeover = nil
		takeover(cp)
		return ErrLeaseLost
	}
	return nil
}

func TestDAGCheckpointTakeover(t *testing.T) {
	for _, tc := range []struct {
		name       string
		nodeErr    error
		wantResult RunState
	}{
		{name: "failed", nodeErr: errors.New("node a failed"), wantResult: StateFailed},
		{name: "chain", wantResult: StateCompleted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exerciseDAGCheckpointTakeover(t, NewMemoryStore(), nil, tc.nodeErr, tc.wantResult)
		})
	}
}

func exerciseDAGCheckpointTakeover(t *testing.T, base Store, expire func(), nodeErr error, wantResult RunState) {
	t.Helper()
	ctx := t.Context()
	store := &checkpointTakeoverStore{Store: base}
	spec := RunSpec{
		WorkspaceID: "workspace", RunID: "run", Domain: DomainAutomation, ClusterID: "test",
		Nodes: []NodeSpec{{ID: "a"}, {ID: "b", Prompt: "next", DependsOn: []string{"a"}}},
	}
	if _, _, err := store.CreateOrGetRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	first, claimed, err := store.ClaimNextRun(ctx, "first", time.Minute, time.Now())
	if err != nil || !claimed {
		t.Fatalf("claim first: %v %v", claimed, err)
	}
	var second RunRecord
	store.takeover = func(_ Checkpoint) {
		if expire != nil {
			expire()
		}
		second, claimed, err = store.ClaimNextRun(ctx, "second", time.Minute, time.Now().Add(2*time.Minute))
		if err != nil || !claimed {
			t.Fatalf("claim second: %v %v", claimed, err)
		}
	}
	firstCalls := make([]string, 0, 2)
	a := &Orchestrator{cfg: Config{
		Store: store,
		NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			firstCalls = append(firstCalls, node.ID)
			return NodeResult{OutputText: "a-output"}, nodeErr
		},
	}}
	_, _, err = a.executeDAG(ctx, first, spec, nil, e2bclient.EnvdTarget{}, newRunProgress(first))
	if !errors.Is(err, ErrLeaseLost) || len(firstCalls) != 1 || firstCalls[0] != "a" {
		t.Fatalf("old worker continued after checkpoint loss: calls=%v err=%v", firstCalls, err)
	}
	var secondCalls []NodeSpec
	b := &Orchestrator{cfg: Config{
		Store: store,
		NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			secondCalls = append(secondCalls, node)
			return NodeResult{OutputText: "b-output"}, nil
		},
	}}
	res, state, err := b.executeDAG(ctx, second, spec, nil, e2bclient.EnvdTarget{}, newRunProgress(second))
	if state != wantResult || (err != nil) != (wantResult == StateFailed) {
		t.Fatalf("takeover: state=%s err=%v result=%+v", state, err, res.Nodes)
	}
	if wantResult == StateFailed {
		if len(secondCalls) != 0 || res.Nodes["a"].Error != nodeErr.Error() {
			t.Fatalf("lost failure evidence: calls=%v nodes=%+v", secondCalls, res.Nodes)
		}
		return
	}
	if len(secondCalls) != 1 || secondCalls[0].ID != "b" || !strings.Contains(secondCalls[0].Prompt, "a-output") || res.Nodes["a"].OutputText != "a-output" {
		t.Fatalf("lost dependency output: calls=%v nodes=%+v", secondCalls, res.Nodes)
	}
}

func TestDAGCheckpointRejectsUnprovenResult(t *testing.T) {
	for _, prior := range []dagengine.State{dagengine.Succeeded, dagengine.Failed, dagengine.Running} {
		t.Run(string(rune('0'+prior)), func(t *testing.T) {
			spec := RunSpec{Nodes: []NodeSpec{{ID: "a"}, {ID: "b", DependsOn: []string{"a"}}}}
			rec := RunRecord{DAGCheckpoint: map[string]dagengine.State{"a": prior}}
			o := &Orchestrator{cfg: Config{NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
				t.Errorf("dispatched node %q without a proven result", node.ID)
				return NodeResult{}, nil
			}}}
			_, state, err := o.executeDAG(t.Context(), rec, spec, nil, e2bclient.EnvdTarget{}, newRunProgress(rec))
			if state != StateFailed || err == nil {
				t.Fatalf("unproven checkpoint state %d: state=%s err=%v", prior, state, err)
			}
		})
	}
}

func TestPostgresDAGCheckpointTakeover(t *testing.T) {
	for _, tc := range []struct {
		name       string
		nodeErr    error
		wantResult RunState
	}{
		{name: "failed", nodeErr: errors.New("node a failed"), wantResult: StateFailed},
		{name: "chain", wantResult: StateCompleted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := openIsolatedPGStore(t)
			exerciseDAGCheckpointTakeover(t, store, func() {
				_, err := store.query.Exec(t.Context(), "UPDATE managed_runs SET lease_until = NOW() - interval '1 second'")
				if err != nil {
					t.Fatal(err)
				}
			}, tc.nodeErr, tc.wantResult)
		})
	}
}

type checkpointFailureStore struct {
	Store
	fail func(Checkpoint) bool
}

func (s *checkpointFailureStore) SaveCheckpoint(ctx context.Context, workspaceID, runID string, epoch uint64, cp Checkpoint) error {
	if s.fail != nil && s.fail(cp) {
		s.fail = nil
		return errors.New("checkpoint unavailable")
	}
	return s.Store.SaveCheckpoint(ctx, workspaceID, runID, epoch, cp)
}

func TestDAGCheckpointRecoversInterruptedBatch(t *testing.T) {
	base := NewMemoryStore()
	started := make(chan struct{})
	release := make(chan struct{})
	store := &checkpointFailureStore{Store: base, fail: func(cp Checkpoint) bool {
		if cp.dagResult == nil || !cp.dagResult.Dispatches["b"].Dispatched {
			return false
		}
		<-started
		close(release)
		return true
	}}
	spec := RunSpec{
		WorkspaceID: "workspace", RunID: "batch", Domain: DomainAutomation, ClusterID: "test",
		Parallelism: 3, Nodes: []NodeSpec{{ID: "a", WorkDir: "/a"}, {ID: "b", WorkDir: "/b"}, {ID: "c", WorkDir: "/c"}},
	}
	ctx := t.Context()
	if _, _, err := store.CreateOrGetRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	first, claimed, err := store.ClaimNextRun(ctx, "first", time.Minute, time.Now())
	if err != nil || !claimed {
		t.Fatalf("claim first: %v %v", claimed, err)
	}
	a := &Orchestrator{cfg: Config{
		Store: store,
		NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			if node.ID != "a" {
				t.Errorf("unexpected dispatch before takeover: %s", node.ID)
			}
			close(started)
			<-release
			return NodeResult{OutputText: "already ran"}, nil
		},
	}}
	if _, _, err := a.executeDAG(ctx, first, spec, nil, e2bclient.EnvdTarget{}, newRunProgress(first)); !errors.Is(err, errDAGCheckpointWrite) {
		t.Fatalf("first execution should stop dispatch: %v", err)
	}
	second, claimed, err := store.ClaimNextRun(ctx, "second", time.Minute, time.Now().Add(2*time.Minute))
	if err != nil || !claimed {
		t.Fatalf("claim second: %v %v", claimed, err)
	}
	if second.Result.Nodes["a"].OutputText != "already ran" || len(second.Result.NodeDispatches) != 0 ||
		second.DAGCheckpoint["b"] != dagengine.Pending || second.DAGCheckpoint["c"] != dagengine.Pending {
		t.Fatalf("unexpected checkpoint: results=%+v dispatches=%+v", second.Result.Nodes, second.Result.NodeDispatches)
	}
	b := &Orchestrator{cfg: Config{
		Store: store,
		NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			if node.ID == "a" {
				t.Error("dispatched a completed node again")
			}
			return NodeResult{OutputText: node.ID + "-output"}, nil
		},
	}}
	res, state, err := b.executeDAG(ctx, second, spec, nil, e2bclient.EnvdTarget{}, newRunProgress(second))
	if err != nil || state != StateCompleted || res.Nodes["b"].OutputText != "b-output" || res.Nodes["c"].OutputText != "c-output" {
		t.Fatalf("resumed batch: state=%s err=%v nodes=%+v", state, err, res.Nodes)
	}
}

func TestPostgresDAGCheckpointRejectsConflictAndExpiredWriter(t *testing.T) {
	store := openIsolatedPGStore(t)
	ctx := t.Context()
	spec := RunSpec{WorkspaceID: "workspace", RunID: "fenced", Domain: DomainTask, ClusterID: "test", Nodes: []NodeSpec{{ID: "a"}}}
	if _, _, err := store.CreateOrGetRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	rec := claimExpectedRunPG(t, store, spec.RunID)
	cp := Checkpoint{
		DAGState: map[string]dagengine.State{"a": dagengine.Succeeded},
		dagResult: &dagResultCheckpoint{Revision: 1, Nodes: map[string]NodeResult{
			"a": {NodeID: "a", Attempt: 1, State: string(StateCompleted), OutputText: "committed"},
		}},
	}
	mustPGNoErr(t, store.SaveCheckpoint(ctx, spec.WorkspaceID, spec.RunID, rec.WriterEpoch, cp), "commit result")
	mustPGNoErr(t, store.SaveCheckpoint(ctx, spec.WorkspaceID, spec.RunID, rec.WriterEpoch, cp), "replay result")
	nr := cp.dagResult.Nodes["a"]
	nr.OutputText = "conflict"
	cp.dagResult.Nodes["a"] = nr
	if err := store.SaveCheckpoint(ctx, spec.WorkspaceID, spec.RunID, rec.WriterEpoch, cp); err == nil {
		t.Fatal("overwrote the committed checkpoint with a conflicting result")
	}
	_, err := store.query.Exec(ctx, "UPDATE managed_runs SET lease_until = NOW() - interval '1 second'")
	mustPGNoErr(t, err, "expire lease")
	cp.dagResult.Revision++
	if err := store.SaveCheckpoint(ctx, spec.WorkspaceID, spec.RunID, rec.WriterEpoch, cp); err == nil {
		t.Fatal("expired writer committed before takeover")
	}
	if err := store.CompleteRun(ctx, spec.WorkspaceID, spec.RunID, rec.WriterEpoch, RunResult{DAGRevision: 1}); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("expired writer finished before takeover: %v", err)
	}
	latest, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read committed checkpoint")
	if latest.Result.Nodes["a"].OutputText != "committed" || latest.Result.DAGRevision != 1 || latest.State != StateRunning {
		t.Fatalf("invalid persisted result: %+v", latest)
	}
}

func TestPostgresWaitingExpiryFencesOlderWait(t *testing.T) {
	store := openIsolatedPGStore(t)
	ctx := t.Context()
	spec := RunSpec{WorkspaceID: "workspace", RunID: "wait-revision", Domain: DomainAutomation, ClusterID: "test", Nodes: []NodeSpec{{ID: "a"}}}
	if _, _, err := store.CreateOrGetRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	a := claimExpectedRunPG(t, store, spec.RunID)
	mustPGNoErr(t, store.SuspendWaitingRun(ctx, spec.WorkspaceID, spec.RunID, a.WriterEpoch, SuspendParams{
		SuspendedAt: now.Add(-time.Hour), WaitExpiresAt: now.Add(-time.Minute),
	}), "park first wait")
	oldWait, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read old waiting revision")
	if err := store.FailRun(ctx, spec.WorkspaceID, spec.RunID, a.WriterEpoch, "stale", a.Result); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("old running writer finalized waiting run: %v", err)
	}
	if _, resumed, err := store.ResumeWaitingRun(ctx, spec.WorkspaceID, spec.RunID, "approved"); err != nil || !resumed {
		t.Fatalf("resume first wait: resumed=%v err=%v", resumed, err)
	}
	b := claimExpectedRunPG(t, store, spec.RunID)
	mustPGNoErr(t, store.SuspendWaitingRun(ctx, spec.WorkspaceID, spec.RunID, b.WriterEpoch, SuspendParams{
		SuspendedAt: now, WaitExpiresAt: now.Add(time.Hour),
	}), "park second wait")
	if _, err := store.expireSingleWaitingRun(ctx, oldWait, now); err == nil {
		t.Fatal("old waiting expiry overwrote newer revision")
	}
	latest, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read new waiting revision")
	if latest.State != StateWaiting || latest.WaitRevision <= oldWait.WaitRevision || latest.WriterEpoch != b.WriterEpoch {
		t.Fatalf("new wait changed: %+v", latest)
	}
	if expired, err := store.ExpireWaitingRuns(ctx, now.Add(2*time.Hour), 1); err != nil || len(expired) != 1 {
		t.Fatalf("current wait did not expire: runs=%+v err=%v", expired, err)
	}
}

type unavailableArtifactStore struct {
	transcriptstore.BlobSink
}

func (unavailableArtifactStore) GetSegment(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("temporary blob read failure")
}

func TestDAGCheckpointVerifiesRecoveredArtifactContents(t *testing.T) {
	ctx := t.Context()
	sink := transcriptstore.NewMemoryBlobSink()
	raw := []byte("ab")
	ref := ArtifactRef{
		Path: "output", ObjectKey: "object", SizeBytes: int64(len(raw)),
		SHA256: fmt.Sprintf("%x", sha256.Sum256(raw)),
	}
	mustPGNoErr(t, sink.PutSegment(ctx, ref.ObjectKey, raw), "store original artifact")
	if err := verifyArtifactReference(ctx, sink, ref); err != nil {
		t.Fatal(err)
	}
	err := verifyArtifactReference(ctx, unavailableArtifactStore{BlobSink: sink}, ref)
	if !errors.Is(err, errDAGDependencyUnavailable) || errors.Is(err, errDAGOutcomeUnknown) {
		t.Fatalf("unavailable read should remain subject to retry: %v", err)
	}
	mustPGNoErr(t, sink.PutSegment(ctx, ref.ObjectKey, []byte("ba")), "simulate same-size artifact corruption")
	err = verifyArtifactReference(ctx, sink, ref)
	if !errors.Is(err, errDAGOutcomeUnknown) || errors.Is(err, errDAGDependencyUnavailable) {
		t.Fatalf("same-size corruption should require reconciliation: %v", err)
	}
}

type trackedDAGSecrets struct {
	SecretStore
	deleted bool
}

func (s *trackedDAGSecrets) DeleteRunSecrets(context.Context, string, string) error {
	s.deleted = true
	return nil
}

func TestDAGCheckpointPreservesCredentialsForRetryOrReconciliation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cause      error
		wantState  RunState
		wantReview bool
	}{
		{name: "dependency outage", cause: errDAGDependencyUnavailable, wantState: StateRunning},
		{name: "missing receipt", cause: errDAGOutcomeUnknown, wantState: StateFailed, wantReview: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := NewMemoryStore()
			spec := RunSpec{WorkspaceID: "workspace", RunID: "review", Domain: DomainTask, ClusterID: "test", Nodes: []NodeSpec{{ID: "a"}}}
			if _, _, err := store.CreateOrGetRun(ctx, spec); err != nil {
				t.Fatal(err)
			}
			rec, claimed, err := store.ClaimNextRun(ctx, "worker", time.Minute, time.Now())
			if err != nil || !claimed {
				t.Fatalf("claim: %v %v", claimed, err)
			}
			secrets := &trackedDAGSecrets{}
			o := &Orchestrator{cfg: Config{Store: store, Secrets: secrets, Live: NewLiveHub(8)}}
			err = o.settleFailedClaimed(ctx, ctx, rec, rec.Result, tc.cause, time.Now(), func(RunState, RunResult, error) {})
			if !errors.Is(err, tc.cause) {
				t.Fatal(err)
			}
			latest, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
			if err != nil || latest.State != tc.wantState || latest.Result.ReconciliationRequired != tc.wantReview || secrets.deleted {
				t.Fatalf("persisted state=%s, review=%v, credentials deleted=%v, read err=%v", latest.State, latest.Result.ReconciliationRequired, secrets.deleted, err)
			}
		})
	}
}

func TestPostgresChildReceiptCannotWakeLaterWait(t *testing.T) {
	store := openIsolatedPGStore(t)
	ctx := t.Context()
	spec := RunSpec{WorkspaceID: "workspace", RunID: "child-receipt", Domain: DomainTask, ClusterID: "test", Nodes: []NodeSpec{{ID: "a"}}}
	if _, _, err := store.CreateOrGetRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	a := claimExpectedRunPG(t, store, spec.RunID)
	_, err := store.RecordInvocation(ctx, InvocationRecord{
		WorkspaceID: spec.WorkspaceID, ParentRunID: spec.RunID, NodeID: "a", Attempt: 1,
		IdempotencyKey: "old-child", ChildTaskID: "old-child", State: InvocationPending,
	})
	mustPGNoErr(t, err, "record old child")
	mustPGNoErr(t, store.ParkWaitingRun(ctx, spec.WorkspaceID, spec.RunID, a.WriterEpoch, "", nil), "park child wait")
	if _, woke, err := store.CompleteInvocationByChildTask(ctx, "old-child", InvocationCompleted, []byte(`{"out":"original"}`)); err != nil || !woke {
		t.Fatalf("initial receipt: woke=%v err=%v", woke, err)
	}
	b := claimExpectedRunPG(t, store, spec.RunID)
	mustPGNoErr(t, store.SuspendWaitingRun(ctx, spec.WorkspaceID, spec.RunID, b.WriterEpoch, SuspendParams{
		SuspendedAt: time.Now(), WaitExpiresAt: time.Now().Add(time.Minute),
	}), "park later human wait")
	inv, woke, err := store.CompleteInvocationByChildTask(ctx, "old-child", InvocationFailed, []byte(`{"out":"changed"}`))
	if err != nil || woke || inv.State != InvocationCompleted || !strings.Contains(string(inv.ResultJSON), "original") {
		t.Fatalf("duplicate receipt: inv=%+v woke=%v err=%v", inv, woke, err)
	}
	latest, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	if err != nil || latest.State != StateWaiting {
		t.Fatalf("later wait changed: state=%s err=%v", latest.State, err)
	}
}

func TestDAGAbortCancelsInFlightWithoutReplayingUnknownEffects(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	base := NewMemoryStore()
	started := make(chan struct{})
	store := &checkpointFailureStore{Store: base, fail: func(cp Checkpoint) bool {
		if cp.dagResult == nil || !cp.dagResult.Dispatches["b"].Dispatched {
			return false
		}
		<-started
		return true
	}}
	spec := RunSpec{
		WorkspaceID: "workspace", RunID: "cancel-drain", Domain: DomainAutomation, ClusterID: "test",
		Parallelism: 2, Nodes: []NodeSpec{{ID: "a", WorkDir: "/a"}, {ID: "b", WorkDir: "/b"}},
	}
	if _, _, err := store.CreateOrGetRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	first, claimed, err := store.ClaimNextRun(ctx, "first", time.Minute, time.Now())
	if err != nil || !claimed {
		t.Fatalf("claim first: %v %v", claimed, err)
	}
	o := &Orchestrator{cfg: Config{
		Store: store,
		NodeExecutor: func(nodeCtx context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			if node.ID != "a" {
				return NodeResult{}, errors.New("unexpected second dispatch")
			}
			close(started)
			<-nodeCtx.Done()
			return NodeResult{}, nodeCtx.Err()
		},
	}}
	exited := make(chan error, 1)
	go func() {
		_, _, err := o.executeDAG(ctx, first, spec, nil, e2bclient.EnvdTarget{}, newRunProgress(first))
		exited <- err
	}()
	select {
	case err := <-exited:
		if !errors.Is(err, errDAGCheckpointWrite) {
			t.Fatalf("unexpected abort error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("aborted DAG waited for in-flight work before canceling its context")
	}
	second, claimed, err := store.ClaimNextRun(ctx, "second", time.Minute, time.Now().Add(2*time.Minute))
	if err != nil || !claimed {
		t.Fatalf("claim second: %v %v", claimed, err)
	}
	if !second.Result.NodeDispatches["a"].Dispatched || second.Result.Nodes["a"].State != "" || second.DAGCheckpoint["b"] != dagengine.Pending {
		t.Fatalf("unknown execution was rewritten: %+v", second)
	}
	_, _, err = o.executeDAG(ctx, second, spec, nil, e2bclient.EnvdTarget{}, newRunProgress(second))
	if !errors.Is(err, errDAGOutcomeUnknown) {
		t.Fatalf("unknown execution should require reconciliation, got %v", err)
	}
}

func TestPostgresConcurrentChildReceiptsWakeParentOnce(t *testing.T) {
	store := openIsolatedPGStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	spec := RunSpec{WorkspaceID: "workspace", RunID: "parallel-receipts", Domain: DomainTask, ClusterID: "test", Nodes: []NodeSpec{{ID: "a"}, {ID: "b"}}}
	if _, _, err := store.CreateOrGetRun(ctx, spec); err != nil {
		t.Fatal(err)
	}
	rec := claimExpectedRunPG(t, store, spec.RunID)
	for _, id := range []string{"a", "b"} {
		_, err := store.RecordInvocation(ctx, InvocationRecord{
			WorkspaceID: spec.WorkspaceID, ParentRunID: spec.RunID, NodeID: id, Attempt: 1,
			IdempotencyKey: id, ChildTaskID: id, State: InvocationPending,
		})
		mustPGNoErr(t, err, "record sibling")
	}
	mustPGNoErr(t, store.ParkWaitingRun(ctx, spec.WorkspaceID, spec.RunID, rec.WriterEpoch, "", nil), "park parent")
	type result struct {
		woke bool
		err  error
	}
	start := make(chan struct{})
	receipts := make(chan result, 2)
	for _, id := range []string{"a", "b"} {
		go func() {
			<-start
			_, woke, err := store.CompleteInvocationByChildTask(ctx, id, InvocationCompleted, nil)
			receipts <- result{woke, err}
		}()
	}
	close(start)
	wakes := 0
	for range 2 {
		receipt := <-receipts
		mustPGNoErr(t, receipt.err, "complete sibling")
		if receipt.woke {
			wakes++
		}
	}
	got, err := store.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read parent")
	if wakes != 1 || got.State != StateQueued {
		t.Fatalf("concurrent sibling acknowledgments missed or duplicated wake: wakes=%d state=%s", wakes, got.State)
	}
}

func TestPostgresChildReceiptRejectsAmbiguousWorkspace(t *testing.T) {
	store := openIsolatedPGStore(t)
	ctx := t.Context()
	for _, workspace := range []string{"first", "second"} {
		spec := RunSpec{WorkspaceID: workspace, RunID: "same-run", Domain: DomainTask, ClusterID: "test", Nodes: []NodeSpec{{ID: "a"}}}
		_, _, err := store.CreateOrGetRun(ctx, spec)
		mustPGNoErr(t, err, "create parent")
		_, err = store.RecordInvocation(ctx, InvocationRecord{
			WorkspaceID: workspace, ParentRunID: spec.RunID, NodeID: "a", Attempt: 1,
			IdempotencyKey: workspace, ChildTaskID: "ambiguous-child", State: InvocationPending,
		})
		mustPGNoErr(t, err, "record ambiguous child")
	}
	if _, _, err := store.CompleteInvocationByChildTask(ctx, "ambiguous-child", InvocationCompleted, nil); !errors.Is(err, ErrInvocationNotFound) {
		t.Fatalf("ambiguous callback should fail closed: %v", err)
	}
	for _, workspace := range []string{"first", "second"} {
		invocations, err := store.ListInvocations(ctx, workspace, "same-run")
		if err != nil || len(invocations) != 1 || invocations[0].State != InvocationPending {
			t.Fatalf("cross-workspace receipt changed stored invocation: %+v err=%v", invocations, err)
		}
	}
}

func TestPostgresLegacyChildWaitRequiresMatchingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mixed bool
	}{
		{name: "child only"},
		{name: "child and human", mixed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := openIsolatedPGStore(t)
			ctx := t.Context()
			spec := RunSpec{WorkspaceID: "workspace", RunID: "old-wait", Domain: DomainAutomation, ClusterID: "test", Nodes: []NodeSpec{{ID: "child"}, {ID: "human"}}}
			_, _, err := store.CreateOrGetRun(ctx, spec)
			mustPGNoErr(t, err, "create parent")
			rec := claimExpectedRunPG(t, store, spec.RunID)
			_, err = store.RecordInvocation(ctx, InvocationRecord{
				WorkspaceID: spec.WorkspaceID, ParentRunID: spec.RunID, NodeID: "child", Attempt: 1,
				IdempotencyKey: "child", ChildTaskID: "child", State: InvocationPending,
			})
			mustPGNoErr(t, err, "record child")
			nodes := map[string]NodeResult{
				"child": {NodeID: "child", Attempt: 1, State: string(StateWaiting), WaitingForChildTasks: true,
					ExternalWait: &automation.ExternalWait{Kind: automation.WaitWorkflowTask, TaskID: "child"}},
			}
			if tc.mixed {
				nodes["human"] = NodeResult{NodeID: "human", State: string(StateWaiting)}
			}
			mustPGNoErr(t, store.SuspendWaitingRun(ctx, spec.WorkspaceID, spec.RunID, rec.WriterEpoch, SuspendParams{
				SuspendedAt: time.Now(), WaitExpiresAt: time.Now().Add(time.Minute), Result: RunResult{Nodes: nodes},
			}), "park legacy wait")
			if _, woke, err := store.CompleteInvocationByChildTask(ctx, "child", InvocationCompleted, nil); err != nil || woke == tc.mixed {
				t.Fatalf("child receipt on legacy wait: woke=%v mixed=%v err=%v", woke, tc.mixed, err)
			}
		})
	}
}
