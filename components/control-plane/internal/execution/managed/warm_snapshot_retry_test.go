package managed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

func TestWarmSnapshotRetryFencesStaleRecords(t *testing.T) {
	t.Parallel()
	t.Run("memory", func(t *testing.T) { exerciseWarmSnapshotRetryFence(t, NewMemoryStore()) })
	t.Run("postgres", func(t *testing.T) { exerciseWarmSnapshotRetryFence(t, openIsolatedPGStore(t)) })
}

func exerciseWarmSnapshotRetryFence(t *testing.T, db Store) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	expected := parkWarmSnapshotTestSession(t, db, warmSnapshotTestSpec("legacy-run"), "legacy-sandbox", now.Add(-time.Minute))
	retryAt := now.Add(warmSnapshotRetryDelay)
	retries := db.(warmSnapshotRetryStore)
	for name, mutate := range map[string]func(*RunRecord){
		"expiry":      func(rec *RunRecord) { rec.WaitExpiresAt = &now },
		"revision":    func(rec *RunRecord) { rec.WaitRevision++ },
		"epoch":       func(rec *RunRecord) { rec.WriterEpoch++ },
		"sandbox":     func(rec *RunRecord) { rec.SandboxID = "different" },
		"incarnation": func(rec *RunRecord) { rec.SandboxIncarnation++ },
		"cluster":     func(rec *RunRecord) { rec.ClusterID = "different" },
		"state":       func(rec *RunRecord) { rec.State = StateQueued },
	} {
		stale := expected
		mutate(&stale)
		if won, err := retries.deferWarmSnapshotRetry(ctx, stale, retryAt); err != nil || won {
			t.Fatalf("stale %s postponed retry: %t, %v", name, won, err)
		}
	}
	captured := expected
	captured.Result.BundleObjectKey = "unpublished/bundle.git"
	if won, err := retries.deferWarmSnapshotRetry(ctx, captured, retryAt); err != nil || !won {
		t.Fatalf("postpone retry: %t, %v", won, err)
	}
	got, err := db.GetRun(ctx, expected.WorkspaceID, expected.RunID)
	mustPGNoErr(t, err, "read postponed session")
	if got.State != StateWaiting || got.WaitKind != WaitKindIdleWarm || got.SandboxID != expected.SandboxID ||
		got.Result.BundleObjectKey != expected.Result.BundleObjectKey || got.WaitRevision != expected.WaitRevision+1 ||
		got.WaitExpiresAt == nil || !got.WaitExpiresAt.Equal(retryAt) {
		t.Fatalf("postponed session: %+v", got)
	}
	assertWarmSnapshotRetryIsStale(t, db, expected, retryAt.Add(time.Minute))
	_, err = db.AppendSessionTurn(ctx, expected.WorkspaceID, expected.RunID, "resume")
	mustPGNoErr(t, err, "resume session")
	assertWarmSnapshotRetryIsStale(t, db, got, retryAt.Add(time.Minute))
	resumed, err := db.GetRun(ctx, expected.WorkspaceID, expected.RunID)
	mustPGNoErr(t, err, "read resumed session")
	if resumed.State != StateQueued || resumed.WaitExpiresAt != nil || resumed.SandboxID != expected.SandboxID {
		t.Fatalf("resumed session: %+v", resumed)
	}
}

func assertWarmSnapshotRetryIsStale(t *testing.T, db Store, expected RunRecord, nextAt time.Time) {
	t.Helper()
	retries := db.(warmSnapshotRetryStore)
	if won, err := retries.deferWarmSnapshotRetry(t.Context(), expected, nextAt); err != nil || won {
		t.Fatalf("stale retry snapshot won: %t, %v", won, err)
	}
	if _, won, err := db.MarkSessionIdleCold(t.Context(), expected); err != nil || won {
		t.Fatalf("stale demotion won: %t, %v", won, err)
	}
}

func TestWarmSnapshotRetryLeavesStaleSandboxAlone(t *testing.T) {
	t.Parallel()
	t.Run("memory", func(t *testing.T) { exerciseWarmSnapshotStaleSandbox(t, NewMemoryStore()) })
	t.Run("postgres", func(t *testing.T) { exerciseWarmSnapshotStaleSandbox(t, openIsolatedPGStore(t)) })
}

func exerciseWarmSnapshotStaleSandbox(t *testing.T, db Store) {
	t.Helper()
	ctx := t.Context()
	cutoff := time.Now().UTC()
	state, server := newMockSessionE2BServer(t)
	secrets := &trackedDAGSecrets{}
	orch := &Orchestrator{cfg: Config{Store: db, Pool: newSessionTestPool(t, "c1", server), Secrets: secrets}}

	stale := parkWarmSnapshotTestSession(t, db, warmSnapshotTestSpec("resumed"), "resumed-sandbox", cutoff)
	_, err := db.AppendSessionTurn(ctx, stale.WorkspaceID, stale.RunID, "resume")
	mustPGNoErr(t, err, "requeue session")
	resumed, claimed, err := db.ClaimNextRun(ctx, "another-worker", time.Minute, time.Now())
	if err != nil || !claimed || resumed.RunID != stale.RunID || resumed.WriterEpoch == stale.WriterEpoch {
		t.Fatalf("takeover: run=%+v, claimed=%t, err=%v", resumed, claimed, err)
	}
	if orch.demoteSingleWarmSession(ctx, stale, cutoff) {
		t.Fatal("resumed session unexpectedly cooled")
	}

	stale = parkWarmSnapshotTestSession(t, db, warmSnapshotTestSpec("canceled"), "canceled-sandbox", cutoff)
	_, err = db.CancelRun(ctx, stale.WorkspaceID, stale.RunID, "canceled concurrently")
	mustPGNoErr(t, err, "cancel session")
	if orch.demoteSingleWarmSession(ctx, stale, cutoff) {
		t.Fatal("canceled session unexpectedly cooled")
	}

	original := parkWarmSnapshotTestSession(t, db, warmSnapshotTestSpec("interrupted"), "interrupted-sandbox", cutoff)
	interrupted, cancel := context.WithCancel(ctx)
	cancel()
	if orch.demoteSingleWarmSession(interrupted, original, cutoff) {
		t.Fatal("interrupted sweep unexpectedly cooled a session")
	}
	latest, err := db.GetRun(ctx, original.WorkspaceID, original.RunID)
	mustPGNoErr(t, err, "read session after interrupted sweep")
	if latest.WaitRevision != original.WaitRevision || latest.SandboxID != original.SandboxID {
		t.Fatalf("interrupted sweep changed warm session: %+v", latest)
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.deletedIDs) > 0 || len(state.timeoutIDs) > 0 || secrets.deleted {
		t.Fatalf("stale sweep affected sandbox or credentials: deletes=%v, renewals=%v, secrets deleted=%t", state.deletedIDs, state.timeoutIDs, secrets.deleted)
	}
}

func TestWarmSnapshotRetryRequiresAvailableSandbox(t *testing.T) {
	t.Parallel()
	cutoff := time.Now().UTC()
	state, server := newMockSessionE2BServer(t)
	for _, sandboxID := range []string{"sandbox-without-pool", ""} {
		db := NewMemoryStore()
		expected := parkWarmSnapshotTestSession(t, db, warmSnapshotTestSpec("unavailable"), sandboxID, cutoff)
		orch := &Orchestrator{cfg: Config{Store: db, Blobs: transcriptstore.NewMemoryBlobSink()}}
		if sandboxID == "" {
			orch.cfg.Pool = newSessionTestPool(t, expected.ClusterID, server)
		}
		n, err := orch.DemoteExpiredIdleWarm(t.Context(), cutoff)
		mustPGNoErr(t, err, "check unavailable sandbox")
		rec, err := db.GetRun(t.Context(), expected.WorkspaceID, expected.RunID)
		mustPGNoErr(t, err, "read session after unavailable sandbox")
		if n != 0 || rec.State != StateWaiting || rec.WaitKind != WaitKindIdleWarm || rec.WaitRevision != expected.WaitRevision+1 {
			t.Fatalf("session with unavailable sandbox was not deferred: %+v", rec)
		}
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.deletedIDs) > 0 || len(state.timeoutIDs) > 0 {
		t.Fatalf("unavailable sandboxes were modified: deletes=%v, renewals=%v", state.deletedIDs, state.timeoutIDs)
	}
}

func TestSessionApprovalSnapshotFailureRetainsSandbox(t *testing.T) {
	t.Parallel()
	spec := warmSnapshotTestSpec("approval")
	state, server := newMockSessionE2BServer(t)
	orch, err := NewOrchestrator(Config{
		Store: NewMemoryStore(), Pool: newSessionTestPool(t, spec.ClusterID, server),
		Blobs: failingPutBlobSink{BlobSink: transcriptstore.NewMemoryBlobSink(), failCheckpoint: true},
		NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			return NodeResult{
				NodeID: node.ID, State: string(StateWaiting),
				PendingApproval: &ToolApprovalRequest{
					ApprovalID: "approval-1", ToolName: "publish", NodeID: node.ID, Attempt: 1, RequestedAt: time.Now().UTC(),
				},
			}, nil
		},
	})
	mustPGNoErr(t, err, "orchestrator")
	_, err = orch.SubmitSession(t.Context(), spec)
	mustPGNoErr(t, err, "submit session")
	if claimed, err := orch.ProcessOne(t.Context()); !claimed || !errors.Is(err, errDAGOutcomeUnknown) {
		t.Fatalf("approval snapshot failure: claimed=%t, err=%v", claimed, err)
	}
	rec, err := orch.GetRun(t.Context(), spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read failed session")
	if rec.State != StateFailed || !rec.Result.ReconciliationRequired || rec.SandboxID != "sbx-sess-1" {
		t.Fatalf("approval checkpoint failure lost the sandbox: %+v", rec)
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.deletedIDs) > 0 {
		t.Fatalf("approval checkpoint failure deleted sandboxes: %v", state.deletedIDs)
	}
}

func TestWarmSnapshotRetryAllowsLaterDemotions(t *testing.T) {
	t.Parallel()
	for _, mode := range []struct {
		name  string
		git   *GitSpec
		blobs transcriptstore.BlobSink
	}{
		{name: "git", git: &GitSpec{RepositoryURL: "https://example.test/repo"}, blobs: transcriptstore.NewMemoryBlobSink()},
		{name: "checkpoint_write_failure", blobs: failingPutBlobSink{BlobSink: transcriptstore.NewMemoryBlobSink(), failCheckpoint: true}},
		{name: "missing_blob_sink"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			t.Run("memory", func(t *testing.T) { exerciseWarmSnapshotRetryQueue(t, NewMemoryStore(), mode.git, mode.blobs) })
			t.Run("postgres", func(t *testing.T) { exerciseWarmSnapshotRetryQueue(t, openIsolatedPGStore(t), mode.git, mode.blobs) })
		})
	}
}

func exerciseWarmSnapshotRetryQueue(t *testing.T, db Store, git *GitSpec, blobs transcriptstore.BlobSink) {
	t.Helper()
	ctx := t.Context()
	cutoff := time.Now().UTC().Truncate(time.Microsecond)
	for i := range 50 {
		spec := warmSnapshotTestSpec(fmt.Sprintf("failed-%02d", i))
		spec.Git = git
		parkWarmSnapshotTestSession(t, db, spec, "sandbox-"+spec.RunID, cutoff.Add(-2*time.Minute))
	}
	spec := warmSnapshotTestSpec("healthy")
	spec.WorkspaceScope = nil
	healthy := parkWarmSnapshotTestSession(t, db, spec, "healthy-sandbox", cutoff.Add(-time.Minute))
	state, server := newMockSessionE2BServer(t)
	orch := &Orchestrator{cfg: Config{Store: db, Pool: newSessionTestPool(t, healthy.ClusterID, server), Blobs: blobs}}
	first, err := orch.DemoteExpiredIdleWarm(ctx, cutoff)
	mustPGNoErr(t, err, "first sweep")
	second, err := orch.DemoteExpiredIdleWarm(ctx, cutoff)
	mustPGNoErr(t, err, "second sweep")
	if first+second != 1 {
		t.Fatalf("healthy session never demoted: %d, %d", first, second)
	}
	if _, isPG := db.(*PostgresStore); isPG && first != 0 {
		t.Fatal("fixture did not put all 50 failing PostgreSQL sessions ahead of the healthy one")
	}
	assertWarmSnapshotRetryQueue(t, db, cutoff, healthy)
	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.deletedIDs) != 1 || state.deletedIDs[0] != healthy.SandboxID {
		t.Fatalf("wrong sandboxes retired: %v", state.deletedIDs)
	}
}

func assertWarmSnapshotRetryQueue(t *testing.T, db Store, cutoff time.Time, healthy RunRecord) {
	t.Helper()
	ctx := t.Context()
	due, err := db.DemoteExpiredIdleWarm(ctx, cutoff, 50)
	mustPGNoErr(t, err, "read retry queue")
	if len(due) != 0 {
		t.Fatalf("failed sessions still eligible immediately: %d", len(due))
	}
	eligibleLater, err := db.DemoteExpiredIdleWarm(ctx, cutoff.Add(5*time.Minute), 50)
	mustPGNoErr(t, err, "read later retry queue")
	if len(eligibleLater) != 50 {
		t.Fatalf("expected all failed sessions eligible after delay, got %d", len(eligibleLater))
	}
	for _, rec := range eligibleLater {
		if rec.SandboxID == "" || rec.WaitExpiresAt.Before(cutoff.Add(warmSnapshotRetryDelay)) ||
			rec.Result.BundleObjectKey != "" || rec.WaitRevision != healthy.WaitRevision+1 {
			t.Fatalf("failed session was retried twice or lost its sandbox: %+v", rec)
		}
	}
	cold, err := db.GetRun(ctx, healthy.WorkspaceID, healthy.RunID)
	mustPGNoErr(t, err, "read healthy session")
	if cold.WaitKind != WaitKindIdleCold || cold.SandboxID != "" {
		t.Fatalf("healthy session was not cooled: %+v", cold)
	}
}

func TestWarmSnapshotSweepBoundsSlowReads(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		sweepBudget  time.Duration
		readTimes    []time.Duration
		firstDemoted int
	}{
		{"snapshot timeout", 10 * time.Second, []time.Duration{2 * time.Second}, 1},
		{"sweep budget", 8 * time.Second, []time.Duration{2 * time.Second, 3 * time.Second}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cutoff := time.Now().UTC()
				blobs := &slowWarmSnapshotBlobSink{}
				orch, db, requests := newWarmSnapshotTimeoutOrchestrator(t, blobs)
				var slow []RunRecord
				for i := range tc.readTimes {
					spec := warmSnapshotTestSpec(fmt.Sprintf("slow-%d", i))
					expires := cutoff.Add(time.Duration(i-len(tc.readTimes)) * time.Second)
					slow = append(slow, parkSlowWarmSnapshotTestSession(t, db, spec, expires))
				}
				healthySpec := warmSnapshotTestSpec("healthy")
				healthySpec.WorkspaceScope = nil
				healthy := parkWarmSnapshotTestSession(t, db, healthySpec, "healthy", cutoff)

				start := time.Now()
				first, err := orch.demoteExpiredIdleWarm(t.Context(), cutoff, tc.sweepBudget, 2*time.Second)
				mustPGNoErr(t, err, "first sweep")
				elapsed := time.Since(start)
				if first != tc.firstDemoted || elapsed != tc.readTimes[len(tc.readTimes)-1] {
					t.Fatalf("first sweep: cooled=%d elapsed=%v", first, elapsed)
				}
				var expectedRequests []string
				for i, rec := range slow {
					retried, err := db.GetRun(t.Context(), rec.WorkspaceID, rec.RunID)
					mustPGNoErr(t, err, "read deferred session")
					retryAt := cutoff.Add(tc.readTimes[i] + warmSnapshotRetryDelay)
					if retried.WaitKind != WaitKindIdleWarm || retried.SandboxID != rec.SandboxID ||
						retried.WaitRevision != rec.WaitRevision+1 || retried.WaitExpiresAt == nil ||
						!retried.WaitExpiresAt.Equal(retryAt) || retried.Result.CheckpointID != rec.Result.CheckpointID {
						t.Fatalf("slow session was not deferred at %v: %+v", retryAt, retried)
					}
					expectedRequests = append(expectedRequests, "POST /sandboxes/"+rec.SandboxID+"/timeout")
				}

				second, err := orch.demoteExpiredIdleWarm(t.Context(), cutoff, tc.sweepBudget, 2*time.Second)
				mustPGNoErr(t, err, "second sweep")
				if first+second != 1 || blobs.reads != len(slow) {
					t.Fatalf("sweep progression: first=%d second=%d slow reads=%d", first, second, blobs.reads)
				}
				cold, err := db.GetRun(t.Context(), healthy.WorkspaceID, healthy.RunID)
				mustPGNoErr(t, err, "read cooled session")
				if cold.WaitKind != WaitKindIdleCold || cold.SandboxID != "" {
					t.Fatalf("healthy session not cooled: %+v", cold)
				}
				expectedRequests = append(expectedRequests, "DELETE /sandboxes/"+healthy.SandboxID)
				if !slices.Equal(requests.calls, expectedRequests) {
					t.Fatalf("sandbox calls: got %v, want %v", requests.calls, expectedRequests)
				}
			})
		})
	}
}

func TestWarmSnapshotSweepCancellationLeavesSessionsUntouched(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cutoff := time.Now().UTC()
		blobs := &slowWarmSnapshotBlobSink{onRead: cancel}
		orch, db, requests := newWarmSnapshotTimeoutOrchestrator(t, blobs)
		slow := parkSlowWarmSnapshotTestSession(t, db, warmSnapshotTestSpec("slow"), cutoff.Add(-time.Second))
		healthySpec := warmSnapshotTestSpec("healthy")
		healthySpec.WorkspaceScope = nil
		healthy := parkWarmSnapshotTestSession(t, db, healthySpec, "healthy", cutoff)

		start := time.Now()
		count, err := orch.DemoteExpiredIdleWarm(ctx, cutoff)
		mustPGNoErr(t, err, "canceled sweep")
		if count != 0 || blobs.reads != 1 || time.Since(start) != 0 || len(requests.calls) > 0 {
			t.Fatalf("canceled sweep: cooled=%d elapsed=%v reads=%d sandbox calls=%v", count, time.Since(start), blobs.reads, requests.calls)
		}
		for _, rec := range []RunRecord{slow, healthy} {
			unchanged, err := db.GetRun(t.Context(), rec.WorkspaceID, rec.RunID)
			mustPGNoErr(t, err, "read session after canceled sweep")
			if unchanged.WaitKind != rec.WaitKind || unchanged.WaitRevision != rec.WaitRevision ||
				unchanged.SandboxID != rec.SandboxID || unchanged.WaitExpiresAt == nil ||
				!unchanged.WaitExpiresAt.Equal(*rec.WaitExpiresAt) || unchanged.Result.CheckpointID != rec.Result.CheckpointID {
				t.Fatalf("canceled sweep changed session: %+v", unchanged)
			}
		}
	})
}

type slowWarmSnapshotBlobSink struct {
	transcriptstore.BlobSink
	onRead func()
	reads  int
}

func (s *slowWarmSnapshotBlobSink) GetSegment(ctx context.Context, _ string) (io.ReadCloser, error) {
	s.reads++
	if s.onRead != nil {
		s.onRead()
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

type orderedWarmSnapshotStore struct{ *MemoryStore }

func (s orderedWarmSnapshotStore) DemoteExpiredIdleWarm(ctx context.Context, now time.Time, limit int) ([]RunRecord, error) {
	due, err := s.MemoryStore.DemoteExpiredIdleWarm(ctx, now, limit)
	slices.SortFunc(due, func(a, b RunRecord) int { return a.WaitExpiresAt.Compare(*b.WaitExpiresAt) })
	return due, err
}

type warmSnapshotSandboxRequests struct{ calls []string }

func (r *warmSnapshotSandboxRequests) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	r.calls = append(r.calls, req.Method+" "+req.URL.Path)
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
}

func newWarmSnapshotTimeoutOrchestrator(t *testing.T, blobs transcriptstore.BlobSink) (*Orchestrator, Store, *warmSnapshotSandboxRequests) {
	t.Helper()
	db := orderedWarmSnapshotStore{NewMemoryStore()}
	requests := &warmSnapshotSandboxRequests{}
	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl-sess",
		ClientConfig: e2bclient.Config{APIURL: "https://e2b.example.test", Transport: requests},
	})
	mustPGNoErr(t, err, "create pool")
	return &Orchestrator{cfg: Config{Store: db, Pool: pool, Blobs: blobs}}, db, requests
}

func parkSlowWarmSnapshotTestSession(t *testing.T, db Store, spec RunSpec, expires time.Time) RunRecord {
	t.Helper()
	return parkWarmSnapshotTestSessionWithResult(t, db, spec, spec.RunID, expires, RunResult{
		CheckpointID: "cp-v2-committed", CheckpointSHA256: strings.Repeat("a", 64),
	})
}

func warmSnapshotTestSpec(id string) RunSpec {
	return RunSpec{
		WorkspaceID: "ws", RunID: id, Domain: DomainSession, ClusterID: "c1", Nodes: []NodeSpec{{ID: "chat"}},
		WorkspaceScope: &workspacesync.TenantScope{OrgID: "org", WorkspaceID: "ws", UserID: id},
	}
}

func parkWarmSnapshotTestSession(t *testing.T, db Store, spec RunSpec, sandboxID string, expires time.Time) RunRecord {
	t.Helper()
	return parkWarmSnapshotTestSessionWithResult(t, db, spec, sandboxID, expires, RunResult{})
}

func parkWarmSnapshotTestSessionWithResult(t *testing.T, db Store, spec RunSpec, sandboxID string, expires time.Time, result RunResult) RunRecord {
	t.Helper()
	ctx := t.Context()
	_, _, err := db.CreateOrGetRun(ctx, spec)
	mustPGNoErr(t, err, "create session")
	run, ok, err := db.ClaimNextRun(ctx, "worker", time.Minute, time.Now())
	if err != nil || !ok || run.RunID != spec.RunID {
		t.Fatalf("claim session %s: %+v, %t, %v", spec.RunID, run, ok, err)
	}
	err = db.ParkSessionIdleWarm(ctx, run.WorkspaceID, run.RunID, run.WriterEpoch, SuspendParams{
		SandboxID: sandboxID, SuspendedAt: expires.Add(-time.Minute), WaitExpiresAt: expires, Result: result,
	})
	mustPGNoErr(t, err, "park warm session")
	run, err = db.GetRun(ctx, run.WorkspaceID, run.RunID)
	mustPGNoErr(t, err, "read warm session")
	return run
}
