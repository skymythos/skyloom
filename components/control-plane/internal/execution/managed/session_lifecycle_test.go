package managed

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

type mockSessionE2BState struct {
	mu          sync.Mutex
	nextSB      int
	createCalls int
	connectIDs  []string
	deletedIDs  []string
	timeoutIDs  []string
}

func newMockSessionE2BServer(t *testing.T) (*mockSessionE2BState, *httptest.Server) {
	t.Helper()
	st := &mockSessionE2BState{}
	archive, err := buildWorkspaceRestoreTar(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded := []byte(base64.StdEncoding.EncodeToString(archive))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			st.mu.Lock()
			st.nextSB++
			id := fmt.Sprintf("sbx-sess-%d", st.nextSB)
			st.createCalls++
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: id, TemplateID: "tpl-sess"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/connect"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/sandboxes/"), "/connect")
			st.mu.Lock()
			st.connectIDs = append(st.connectIDs, id)
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: id, TemplateID: "tpl-sess"})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/sandboxes/"):
			id := strings.TrimPrefix(r.URL.Path, "/sandboxes/")
			st.mu.Lock()
			st.deletedIDs = append(st.deletedIDs, id)
			st.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/timeout"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/sandboxes/"), "/timeout")
			st.mu.Lock()
			st.timeoutIDs = append(st.timeoutIDs, id)
			st.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			if body, _ := io.ReadAll(r.Body); strings.Contains(string(body), "fusion-snapshot.") {
				writeConnectEvent(w, map[string]any{"event": map[string]any{"data": map[string]any{"stdout": encoded}}})
			}
			writeConnectEvent(w, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}})
			writeConnectRawFrame(w, 0x02, []byte(`{}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return st, srv
}

func newSessionTestPool(t *testing.T, clusterID string, srv *httptest.Server) *e2bpool.Pool {
	t.Helper()
	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: clusterID, DefaultTemplate: "tpl-sess",
		ClientConfig: e2bclient.Config{
			APIURL:        srv.URL,
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: srv.Listener.Addr().String(),
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	return pool
}

type failingPutBlobSink struct {
	transcriptstore.BlobSink
	failCheckpoint bool
}

func (f failingPutBlobSink) PutSegment(ctx context.Context, key string, data []byte) error {
	if f.failCheckpoint && strings.Contains(key, "/checkpoints/cp-") {
		return errors.New("s3 checkpoint write error")
	}
	return f.BlobSink.PutSegment(ctx, key, data)
}

func TestSessionMultiTurnWarmColdAndRestoreLifecycle(t *testing.T) {
	t.Parallel()

	st, srv := newMockSessionE2BServer(t)
	pool := newSessionTestPool(t, "e2b-s1", srv)
	store := NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()

	var seenInputs []string
	orch, err := NewOrchestrator(Config{
		Pool: pool, Store: store, Blobs: blobs,
		NodeExecutor: func(_ context.Context, rec RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, _ NodeSpec) (NodeResult, error) {
			seenInputs = append(seenInputs, rec.Result.PendingInput)
			return NodeResult{NodeID: "chat", State: string(StateCompleted), OutputText: "reply:" + rec.Result.PendingInput}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	if _, err := orch.SubmitSession(t.Context(), RunSpec{
		WorkspaceID: "ws", RunID: "bad-domain", Domain: DomainAutomation, ClusterID: "e2b-s1", Nodes: []NodeSpec{{ID: "chat"}},
	}); !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("SubmitSession DomainAutomation err = %v, want ErrInvalidSpec", err)
	}

	scope := &workspacesync.TenantScope{OrgID: "org-1", WorkspaceID: "ws", UserID: "sess-1"}
	spec := RunSpec{
		WorkspaceID: "ws", RunID: "sess-1", Domain: DomainSession, ClusterID: "e2b-s1",
		WorkspaceScope: scope,
		Session:        &SessionSpec{WarmIdleTTLSeconds: 60},
		Nodes:          []NodeSpec{{ID: "chat", Prompt: "base"}},
	}
	if _, err := orch.SubmitSession(t.Context(), spec); err != nil {
		t.Fatalf("SubmitSession: %v", err)
	}

	// Turn 1 -> waiting(idle_warm) keeping sbx-sess-1.
	if ok, err := orch.ProcessOne(t.Context()); err != nil || !ok {
		t.Fatalf("Turn 1 ProcessOne = %v ok=%v", err, ok)
	}
	rec, err := orch.GetRun(t.Context(), "ws", "sess-1")
	if err != nil || rec.State != StateWaiting || rec.WaitKind != WaitKindIdleWarm || rec.SandboxID != "sbx-sess-1" || rec.Result.TurnCount != 1 {
		t.Fatalf("after Turn 1 = %#v err=%v", rec, err)
	}

	// Turn 2 while warm -> reuses sbx-sess-1 with 0 new createCalls.
	if _, err := orch.AppendSessionTurn(t.Context(), "ws", "sess-1", "turn-2"); err != nil {
		t.Fatalf("AppendSessionTurn 2: %v", err)
	}
	if ok, err := orch.ProcessOne(t.Context()); err != nil || !ok {
		t.Fatalf("Turn 2 ProcessOne = %v ok=%v", err, ok)
	}
	rec, _ = orch.GetRun(t.Context(), "ws", "sess-1")
	if rec.Result.TurnCount != 2 || rec.SandboxID != "sbx-sess-1" {
		t.Fatalf("after Turn 2 = %#v", rec)
	}

	// Simulate TTL expiry: ExpireWaitingRuns MUST NOT fail idle_warm; DemoteExpiredIdleWarm moves to idle_cold.
	future := time.Now().UTC().Add(2 * time.Hour)
	if expCount, err := orch.ExpireWaitingRuns(t.Context(), future); err != nil || expCount != 0 {
		t.Fatalf("ExpireWaitingRuns expCount=%d err=%v, want 0", expCount, err)
	}
	demoted, err := orch.DemoteExpiredIdleWarm(t.Context(), future)
	if err != nil || demoted != 1 {
		t.Fatalf("DemoteExpiredIdleWarm = %d err=%v", demoted, err)
	}
	rec, _ = orch.GetRun(t.Context(), "ws", "sess-1")
	if rec.State != StateWaiting || rec.WaitKind != WaitKindIdleCold || rec.SandboxID != "" {
		t.Fatalf("after idle_cold demotion = %#v", rec)
	}

	// Turn 3 after idle_cold -> allocates new sandbox sbx-sess-2 and completes turn.
	if _, err := orch.AppendSessionTurn(t.Context(), "ws", "sess-1", "turn-3"); err != nil {
		t.Fatalf("AppendSessionTurn 3: %v", err)
	}
	if ok, err := orch.ProcessOne(t.Context()); err != nil || !ok {
		t.Fatalf("Turn 3 ProcessOne = %v ok=%v", err, ok)
	}
	rec, _ = orch.GetRun(t.Context(), "ws", "sess-1")
	if rec.Result.TurnCount != 3 || rec.SandboxID != "sbx-sess-2" {
		t.Fatalf("after Turn 3 = %#v", rec)
	}
	st.mu.Lock()
	createCalls, connects := st.createCalls, len(st.connectIDs)
	st.mu.Unlock()
	if createCalls != 2 || connects == 0 || len(seenInputs) != 3 {
		t.Fatalf("sandbox reuse stats create=%d connect=%d turns=%v", createCalls, connects, seenInputs)
	}
}

func TestDemoteExpiredIdleWarmSnapshotFailureRetainsSession(t *testing.T) {
	t.Parallel()
	t.Run("memory", func(t *testing.T) { exerciseWarmSnapshotFailureRecovery(t, NewMemoryStore()) })
	t.Run("postgres", func(t *testing.T) { exerciseWarmSnapshotFailureRecovery(t, openIsolatedPGStore(t)) })
}

func exerciseWarmSnapshotFailureRecovery(t *testing.T, store Store) {
	t.Helper()
	ctx := t.Context()
	st, srv := newMockSessionE2BServer(t)
	pool := newSessionTestPool(t, "e2b-fail", srv)
	blobs := transcriptstore.NewMemoryBlobSink()
	secrets := &trackedDAGSecrets{}
	orch, err := NewOrchestrator(Config{
		Pool: pool, Store: store, Blobs: blobs,
		NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, _ NodeSpec) (NodeResult, error) {
			return NodeResult{NodeID: "n1", State: string(StateCompleted)}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	scope := &workspacesync.TenantScope{OrgID: "org-1", WorkspaceID: "ws", UserID: "sess-snap-fail"}
	spec := RunSpec{
		WorkspaceID: "ws", RunID: "sess-snap-fail", Domain: DomainSession, ClusterID: "e2b-fail",
		WorkspaceScope: scope, Session: &SessionSpec{WarmIdleTTLSeconds: 10}, Nodes: []NodeSpec{{ID: "n1"}},
	}
	_, err = orch.SubmitSession(ctx, spec)
	mustPGNoErr(t, err, "submit session")
	if ok, err := orch.ProcessOne(ctx); err != nil || !ok {
		t.Fatalf("first turn: claimed=%v, err=%v", ok, err)
	}
	cutoff := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	if demoted, err := orch.DemoteExpiredIdleWarm(ctx, cutoff); err != nil || demoted != 1 {
		t.Fatalf("first cooling: demoted=%d, err=%v", demoted, err)
	}
	_, err = orch.AppendSessionTurn(ctx, spec.WorkspaceID, spec.RunID, "follow-up")
	mustPGNoErr(t, err, "queue next turn")
	if ok, err := orch.ProcessOne(ctx); err != nil || !ok {
		t.Fatalf("second turn: claimed=%v, err=%v", ok, err)
	}
	before, err := orch.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read warm session")
	if before.WaitKind != WaitKindIdleWarm || before.SandboxID != "sbx-sess-2" || before.Result.CheckpointID == "" || before.Result.CheckpointSHA256 == "" {
		t.Fatalf("invalid fixture: %+v", before)
	}
	st.mu.Lock()
	timeoutsBefore := len(st.timeoutIDs)
	st.mu.Unlock()
	orch.cfg.Secrets = secrets
	orch.cfg.Blobs = failingPutBlobSink{BlobSink: blobs, failCheckpoint: true}

	if demoted, err := orch.DemoteExpiredIdleWarm(ctx, cutoff); err != nil || demoted != 0 {
		t.Fatalf("failed cooling: demoted=%d, err=%v", demoted, err)
	}
	retry, err := orch.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read postponed session")
	if retry.State != StateWaiting || retry.WaitKind != WaitKindIdleWarm || retry.SandboxID != before.SandboxID ||
		retry.WaitRevision != before.WaitRevision+1 || retry.WaitExpiresAt == nil || !retry.WaitExpiresAt.Equal(cutoff.Add(warmSnapshotRetryDelay)) ||
		retry.Result.CheckpointID != before.Result.CheckpointID || retry.Result.CheckpointSHA256 != before.Result.CheckpointSHA256 || secrets.deleted {
		t.Fatalf("workspace or credentials lost after checkpoint failure: %+v, secrets deleted=%t", retry, secrets.deleted)
	}
	st.mu.Lock()
	renewed := len(st.timeoutIDs) == timeoutsBefore+1 && st.timeoutIDs[timeoutsBefore] == before.SandboxID
	deletedBeforeRetry := len(st.deletedIDs)
	st.mu.Unlock()
	if !renewed || deletedBeforeRetry != 1 {
		t.Fatalf("failed cooling: retained sandbox renewed=%t, deletions=%d", renewed, deletedBeforeRetry)
	}

	orch.cfg.Blobs = blobs
	if demoted, err := orch.DemoteExpiredIdleWarm(ctx, cutoff); err != nil || demoted != 0 {
		t.Fatalf("cooled before retry time: demoted=%d, err=%v", demoted, err)
	}
	if demoted, err := orch.DemoteExpiredIdleWarm(ctx, *retry.WaitExpiresAt); err != nil || demoted != 1 {
		t.Fatalf("retry cooling: demoted=%d, err=%v", demoted, err)
	}
	cold, err := orch.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read cooled session")
	if cold.State != StateWaiting || cold.WaitKind != WaitKindIdleCold || cold.SandboxID != "" || cold.Result.CheckpointID == before.Result.CheckpointID {
		t.Fatalf("cooled without a successor checkpoint: %+v", cold)
	}
	got, err := workspacesync.NewSnapshotEngine(blobs).LoadSnapshot(ctx, *scope, cold.Result.CheckpointID, cold.Result.CheckpointSHA256)
	mustPGNoErr(t, err, "load successor checkpoint")
	if got.ParentID != before.Result.CheckpointID || secrets.deleted {
		t.Fatalf("successor checkpoint parent=%q, secrets deleted=%t", got.ParentID, secrets.deleted)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.deletedIDs) != 2 || st.deletedIDs[1] != before.SandboxID {
		t.Fatalf("wrong sandboxes retired: %v", st.deletedIDs)
	}
}

func TestResolveToolApprovalConcurrentCAS(t *testing.T) {
	t.Parallel()

	st, srv := newMockSessionE2BServer(t)
	pool := newSessionTestPool(t, "e2b-apr", srv)
	store := NewMemoryStore()
	var turn atomic.Int32
	orch, err := NewOrchestrator(Config{
		Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, rec RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, _ NodeSpec) (NodeResult, error) {
			if turn.Add(1) == 1 {
				return NodeResult{
					NodeID: "n1", State: string(StateWaiting),
					PendingApproval: &ToolApprovalRequest{
						ApprovalID: "apr-3220", ToolName: "issue_refund", NodeID: "n1", Attempt: 1, RequestedAt: time.Now().UTC(),
					},
				}, nil
			}
			if rec.Result.LastApprovalDecision == nil || !rec.Result.LastApprovalDecision.Approved || rec.Result.LastApprovalDecision.ToolName != "issue_refund" {
				return NodeResult{}, fmt.Errorf("missing approved tool context: %#v", rec.Result.LastApprovalDecision)
			}
			return NodeResult{NodeID: "n1", State: string(StateCompleted), OutputText: "refunded"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	if _, err := orch.SubmitSession(t.Context(), RunSpec{
		WorkspaceID: "ws", RunID: "sess-apr", Domain: DomainSession, ClusterID: "e2b-apr",
		Session: &SessionSpec{ApprovalTimeoutSeconds: 120},
		Nodes:   []NodeSpec{{ID: "n1"}},
	}); err != nil {
		t.Fatalf("SubmitSession: %v", err)
	}
	if ok, err := orch.ProcessOne(t.Context()); err != nil || !ok {
		t.Fatalf("initial ProcessOne = %v ok=%v", err, ok)
	}
	waitingRec, _ := orch.GetRun(t.Context(), "ws", "sess-apr")
	if waitingRec.State != StateWaiting || waitingRec.WaitKind != WaitKindApproval || waitingRec.SandboxID != "" || waitingRec.PendingApproval == nil {
		t.Fatalf("expected StateWaiting approval without sandbox, got %#v", waitingRec)
	}
	st.mu.Lock()
	deletedCount := len(st.deletedIDs)
	st.mu.Unlock()
	if deletedCount != 1 {
		t.Fatalf("expected approval suspend to delete sandbox immediately, got %d", deletedCount)
	}
	if _, wonWrongRev, errWrongRev := orch.ResolveToolApproval(t.Context(), "ws", "sess-apr", "apr-3220", waitingRec.WaitRevision+99, ToolApprovalDecision{
		Approved: true, ActorID: "stale-actor",
	}); wonWrongRev || !errors.Is(errWrongRev, ErrApprovalConflict) {
		t.Fatalf("wrong WaitRevision = won=%v err=%v, want ErrApprovalConflict", wonWrongRev, errWrongRev)
	}

	const competitors = 10
	var wins atomic.Int32
	var conflicts atomic.Int32
	var wg sync.WaitGroup
	for i := range competitors {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, won, rErr := orch.ResolveToolApproval(t.Context(), "ws", "sess-apr", "apr-3220", waitingRec.WaitRevision, ToolApprovalDecision{
				Approved: true, ActorID: fmt.Sprintf("user-%d", idx), Channel: "lark",
			})
			if won && rErr == nil {
				wins.Add(1)
			} else if errors.Is(rErr, ErrApprovalConflict) {
				conflicts.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if wins.Load() != 1 || conflicts.Load() != competitors-1 {
		t.Fatalf("CAS race wins=%d conflicts=%d, want 1 and %d", wins.Load(), conflicts.Load(), competitors-1)
	}

	if ok, err := orch.ProcessOne(t.Context()); err != nil || !ok {
		t.Fatalf("resumed ProcessOne = %v ok=%v", err, ok)
	}
	after, _ := orch.GetRun(t.Context(), "ws", "sess-apr")
	if after.State != StateWaiting || after.WaitKind != WaitKindIdleWarm || after.Result.TurnCount != 1 {
		t.Fatalf("after approval resume = %#v", after)
	}
}

func TestAppendSessionTurnRejectedWhileApprovalPending(t *testing.T) {
	t.Parallel()

	store := NewMemoryStore()
	_, _, _ = store.CreateOrGetRun(t.Context(), RunSpec{
		WorkspaceID: "ws", RunID: "sess-busy", Domain: DomainSession, ClusterID: "c1", Nodes: []NodeSpec{{ID: "n1"}},
	})
	if _, err := store.AppendSessionTurn(t.Context(), "ws", "sess-busy", "hi"); !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("queued session err = %v, want ErrSessionBusy", err)
	}
	claimed, _, _ := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if _, err := store.AppendSessionTurn(t.Context(), "ws", "sess-busy", "hi"); !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("running session err = %v, want ErrSessionBusy", err)
	}
	now := time.Now().UTC()
	if err := store.SuspendWaitingRun(t.Context(), "ws", "sess-busy", claimed.WriterEpoch, SuspendParams{
		WaitKind: WaitKindApproval, SuspendedAt: now, WaitExpiresAt: now.Add(time.Hour),
		PendingApproval: &ToolApprovalRequest{ApprovalID: "apr-1", ToolName: "issue_refund", NodeID: "n1", Attempt: 1, RequestedAt: now},
	}); err != nil {
		t.Fatalf("SuspendWaitingRun: %v", err)
	}
	if _, err := store.AppendSessionTurn(t.Context(), "ws", "sess-busy", "bypass"); !errors.Is(err, ErrApprovalPending) {
		t.Fatalf("approval waiting err = %v, want ErrApprovalPending", err)
	}
	if _, err := store.CancelRun(t.Context(), "ws", "sess-busy", "done"); err != nil {
		t.Fatalf("CancelRun: %v", err)
	}
	if _, err := store.AppendSessionTurn(t.Context(), "ws", "sess-busy", "after cancel"); !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("terminal session err = %v, want ErrInvalidSpec", err)
	}
}

func TestSessionStaleCleanupDoesNotKillWarmSandbox(t *testing.T) {
	t.Parallel()

	var deletes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sbx-warm" {
			deletes.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	pool := newSessionTestPool(t, "c-warm", srv)
	store := NewMemoryStore()
	orch, _ := NewOrchestrator(Config{Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink()})
	_, _, _ = store.CreateOrGetRun(t.Context(), RunSpec{
		WorkspaceID: "ws", RunID: "sess-warm", Domain: DomainSession, ClusterID: "c-warm", Nodes: []NodeSpec{{ID: "n1"}},
	})
	now := time.Now().UTC()
	c1, _, _ := store.ClaimNextRun(t.Context(), "w1", time.Minute, now)
	if err := store.ParkSessionIdleWarm(t.Context(), "ws", "sess-warm", c1.WriterEpoch, SuspendParams{
		SandboxID: "sbx-warm", SuspendedAt: now, WaitExpiresAt: now.Add(5 * time.Minute), WaitKind: WaitKindIdleWarm,
	}); err != nil {
		t.Fatalf("ParkSessionIdleWarm: %v", err)
	}
	orch.cleanupRunSandbox(t.Context(), "c-warm", "sbx-warm", "ws", "sess-warm", c1.WriterEpoch, false)
	if deletes.Load() != 0 {
		t.Fatalf("cleanupRunSandbox deleted warm sandbox during idle_warm wait")
	}

	if _, err := store.AppendSessionTurn(t.Context(), "ws", "sess-warm", "next"); err != nil {
		t.Fatalf("AppendSessionTurn: %v", err)
	}
	_, _, _ = store.ClaimNextRun(t.Context(), "w2", time.Minute, now.Add(time.Second))
	orch.cleanupRunSandbox(t.Context(), "c-warm", "sbx-warm", "ws", "sess-warm", c1.WriterEpoch, false)
	if deletes.Load() != 0 {
		t.Fatalf("stale epoch cleanup deleted active Turn 2 sandbox")
	}

	if got := (&SessionSpec{ApprovalTimeoutSeconds: 90}).ApprovalTimeout(); got != 90*time.Second {
		t.Fatalf("ApprovalTimeout = %v, want 90s", got)
	}
	_ = io.Discard
}
