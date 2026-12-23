package managed_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestMultiChildInvocationsAndNoLostWakeup(t *testing.T) {
	t.Parallel()

	// 1) Multi-child invocations on same (node, attempt) with distinct idempotency keys.
	store := managed.NewMemoryStore()
	if _, _, err := store.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-multi", Domain: managed.DomainAutomation, ClusterID: "c1",
		Nodes: []managed.NodeSpec{{ID: "n1"}},
	}); err != nil {
		t.Fatalf("CreateOrGetRun: %v", err)
	}
	rec, ok, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("ClaimNextRun ok=%v err=%v", ok, err)
	}
	for _, item := range []struct{ key, child string }{{"k-1", "child-1"}, {"k-2", "child-2"}} {
		if _, err := store.RecordInvocation(t.Context(), managed.InvocationRecord{
			WorkspaceID: "ws", ParentRunID: "run-multi", NodeID: "n1", Attempt: 1,
			IdempotencyKey: item.key, ChildTaskID: item.child, State: managed.InvocationPending,
		}); err != nil {
			t.Fatalf("RecordInvocation(%s): %v", item.key, err)
		}
	}
	if err := store.ParkWaitingRun(t.Context(), "ws", "run-multi", rec.WriterEpoch, "", nil); err != nil {
		t.Fatalf("ParkWaitingRun: %v", err)
	}
	if _, woke, err := store.CompleteInvocationByChildTask(t.Context(), "child-1", managed.InvocationCompleted, []byte(`{"n":1}`)); err != nil || woke {
		t.Fatalf("expected woke=false while child-2 pending, got woke=%v err=%v", woke, err)
	}
	if _, woke, err := store.CompleteInvocationByChildTask(t.Context(), "child-2", managed.InvocationCompleted, []byte(`{"n":2}`)); err != nil || !woke {
		t.Fatalf("expected woke=true when final sibling finished, got woke=%v err=%v", woke, err)
	}
	afterWake, _ := store.GetRun(t.Context(), "ws", "run-multi")
	if afterWake.State != managed.StateQueued {
		t.Fatalf("expected StateQueued after all children complete, got %s", afterWake.State)
	}

	// 2) Fast child completion race on ParkForChildTask & MCP-parked ProcessOne.
	raceStore := managed.NewMemoryStore()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-fast", TemplateID: "tpl"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	var step atomic.Int32
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:  pool,
		Store: raceStore,
		Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(ctx context.Context, r managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			if node.ID == "mcp-fast" && step.Add(1) == 1 {
				// Child completes while parent run is still StateRunning!
				if _, err := raceStore.RecordInvocation(ctx, managed.InvocationRecord{
					WorkspaceID: r.WorkspaceID, ParentRunID: r.RunID, NodeID: node.ID, Attempt: 1,
					IdempotencyKey: "k-mcp-fast", ChildTaskID: "child-mcp-fast", State: managed.InvocationPending,
				}); err != nil {
					return managed.NodeResult{}, err
				}
				if _, woke, err := orchWakeHelper(ctx, raceStore, "child-mcp-fast"); err != nil || woke {
					t.Fatalf("expected woke=false before park, got woke=%v err=%v", woke, err)
				}
				return managed.NodeResult{NodeID: node.ID, State: string(managed.StateWaiting), WaitingForChildTasks: true}, nil
			}
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted), OutputText: "done"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	// 2a) Fast child completion before ParkForChildTask.
	_, _ = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-fast-park", Domain: managed.DomainAutomation, ClusterID: "c1",
		Nodes: []managed.NodeSpec{{ID: "w1"}},
	})
	fastRec, ok, err := raceStore.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("claim next: %v", err)
	}
	_, _, _ = orch.WakeChildTask(t.Context(), "missing-child", managed.InvocationCompleted, nil)
	_, _ = raceStore.RecordInvocation(t.Context(), managed.InvocationRecord{
		WorkspaceID: "ws", ParentRunID: fastRec.RunID, NodeID: "w1", Attempt: 1,
		IdempotencyKey: "k-race", ChildTaskID: "child-race", State: managed.InvocationPending,
	})
	if _, woke, err := orch.WakeChildTask(t.Context(), "child-race", managed.InvocationCompleted, []byte(`{"ok":true}`)); err != nil || woke {
		t.Fatalf("expected WakeChildTask woke=false before park, got woke=%v err=%v", woke, err)
	}
	if _, err := orch.ParkForChildTask(t.Context(), fastRec, "w1", 1, "k-race", "child-race", map[string]dagengine.State{"w1": dagengine.Pending}); err != nil {
		t.Fatalf("ParkForChildTask: %v", err)
	}
	fastAfter, _ := orch.GetRun(t.Context(), "ws", fastRec.RunID)
	if fastAfter.State != managed.StateQueued {
		t.Fatalf("expected fast-completed ParkForChildTask reconciled to StateQueued, got %s", fastAfter.State)
	}
	fastClaimed, _, _ := raceStore.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	_ = raceStore.CompleteRun(t.Context(), "ws", fastRec.RunID, fastClaimed.WriterEpoch, managed.RunResult{})

	// 2b) Fast MCP child completion during ProcessOne must converge without lost wakeup.
	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-mcp-fast", Domain: managed.DomainAutomation, ClusterID: "c1",
		Nodes: []managed.NodeSpec{{ID: "mcp-fast"}},
	})
	if err != nil {
		t.Fatalf("SubmitRun mcp-fast: %v", err)
	}
	if claimed, pErr := orch.ProcessOne(t.Context()); !claimed || pErr != nil {
		t.Fatalf("ProcessOne #1 claimed=%v err=%v", claimed, pErr)
	}
	mid, _ := orch.GetRun(t.Context(), "ws", "run-mcp-fast")
	if mid.State != managed.StateQueued {
		t.Fatalf("expected MCP fast-child run reconciled to StateQueued, got %s", mid.State)
	}
	if claimed, pErr := orch.ProcessOne(t.Context()); !claimed || pErr != nil {
		t.Fatalf("ProcessOne #2 claimed=%v err=%v", claimed, pErr)
	}
	finalRec, _ := orch.GetRun(t.Context(), "ws", "run-mcp-fast")
	if finalRec.State != managed.StateCompleted {
		t.Fatalf("expected StateCompleted on second pass, got %s", finalRec.State)
	}

	// 2c) Human approval waiting node (WaitingForChildTasks=false) stays StateWaiting even when no child is pending.
	_, _ = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-human-wait", Domain: managed.DomainAutomation, ClusterID: "c1",
		Nodes: []managed.NodeSpec{{ID: "human"}},
	})
	if _, err := raceStore.RecordInvocation(t.Context(), managed.InvocationRecord{
		WorkspaceID: "ws", ParentRunID: "run-human-wait", NodeID: "human", Attempt: 1,
		IdempotencyKey: "k-human-done", ChildTaskID: "child-human-done", State: managed.InvocationCompleted,
	}); err != nil {
		t.Fatalf("RecordInvocation human: %v", err)
	}
	orchHuman, _ := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: raceStore, Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(context.Context, managed.RunRecord, *e2bclient.Client, e2bclient.EnvdTarget, managed.NodeSpec) (managed.NodeResult, error) {
			return managed.NodeResult{NodeID: "human", State: string(managed.StateWaiting), WaitingForChildTasks: false}, nil
		},
	})
	if claimed, pErr := orchHuman.ProcessOne(t.Context()); !claimed || pErr != nil {
		t.Fatalf("ProcessOne human claimed=%v err=%v", claimed, pErr)
	}
	humanAfter, _ := orchHuman.GetRun(t.Context(), "ws", "run-human-wait")
	if humanAfter.State != managed.StateWaiting {
		t.Fatalf("expected human approval run to remain StateWaiting, got %s", humanAfter.State)
	}
}

func orchWakeHelper(ctx context.Context, store managed.Store, childID string) (managed.InvocationRecord, bool, error) {
	return store.CompleteInvocationByChildTask(ctx, childID, managed.InvocationCompleted, []byte(`{"fast":true}`))
}

type spyCheckpointStore struct {
	managed.Store
	checkpointSaves atomic.Int32
}

func (s *spyCheckpointStore) SaveCheckpoint(ctx context.Context, workspaceID, runID string, epoch uint64, cp managed.Checkpoint) error {
	s.checkpointSaves.Add(1)
	return s.Store.SaveCheckpoint(ctx, workspaceID, runID, epoch, cp)
}

func TestGlobalMonotonicSeqResumeSegIndexListRunSegmentsAndTraceParent(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	uploadedConfigs := map[string]string{}
	eventsCh := make(chan []byte, 16)
	stopHandlers := make(chan struct{})
	sigCh := make(chan struct{}, 8)

	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-seq", TemplateID: "tpl"})
		case r.URL.Path == "/files":
			captureUploadedFile(r, &mu, uploadedConfigs)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/process.Process/Start" || r.URL.Path == "/process.Process/Connect":
			streamShimFrames(t, w, r, eventsCh, sigCh, stopHandlers)
		case r.URL.Path == "/process.Process/SendSignal":
			if !rejectConflictingManagedSelector(r, w) {
				return
			}
			select {
			case sigCh <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/process.Process/SendInput":
			if !handleShimInput(r, w, eventsCh) {
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer acpSrv.Close()
	defer close(stopHandlers)

	base := managed.NewMemoryStore()
	store := &spyCheckpointStore{Store: base}
	blobs := transcriptstore.NewMemoryBlobSink()
	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{APIURL: acpSrv.URL, SandboxDomain: "e2b.local", DataScheme: "http", DataProxyAddr: acpSrv.Listener.Addr().String()},
	})
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: store, Blobs: blobs,
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-seq", RunID: "run-seq", Domain: managed.DomainTask, ClusterID: "c1",
		Nodes: []managed.NodeSpec{
			{ID: "n1", RuntimeID: "codex", Prompt: "step 1"},
			{ID: "n2", DependsOn: []string{"n1"}, RuntimeID: "codex", Prompt: "step 2"},
		},
	})
	if err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	const wantTrace = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	claimed, ok, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("pre-claim ok=%v err=%v", ok, err)
	}
	if err := store.SaveTraceParent(t.Context(), "ws-seq", "run-seq", claimed.WriterEpoch, wantTrace); err != nil {
		t.Fatalf("SaveTraceParent: %v", err)
	}
	// Pre-commit segment 0 on n1 attempt 1, park, and resume so resume must advance StartSegIndex to 1.
	preW, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key: transcriptstore.CorrelationKey{
			WorkspaceID: "ws-seq", RunID: "run-seq", NodeID: "n1", Attempt: 1, WriterEpoch: claimed.WriterEpoch,
		},
		BlobSink: blobs, IndexStore: store, StartSeq: 0,
	})
	if err != nil {
		t.Fatalf("pre StreamWriter: %v", err)
	}
	if _, err := preW.Append(t.Context(), transcriptstore.EventRecord{Seq: 1, Kind: "acp.frame", Payload: []byte(`{"line":"pre"}`)}); err != nil {
		t.Fatalf("pre Append: %v", err)
	}
	if err := preW.Close(t.Context()); err != nil {
		t.Fatalf("pre Close: %v", err)
	}
	if err := store.ParkWaitingRun(t.Context(), "ws-seq", "run-seq", claimed.WriterEpoch, "", nil); err != nil {
		t.Fatalf("ParkWaitingRun: %v", err)
	}
	if _, woke, err := store.ResumeWaitingRun(t.Context(), "ws-seq", "run-seq", ""); err != nil || !woke {
		t.Fatalf("ResumeWaitingRun woke=%v err=%v", woke, err)
	}

	if claimed, pErr := orch.ProcessOne(t.Context()); !claimed || pErr != nil {
		t.Fatalf("ProcessOne claimed=%v err=%v", claimed, pErr)
	}
	finalRec, _ := orch.GetRun(t.Context(), "ws-seq", "run-seq")
	if finalRec.State != managed.StateCompleted {
		t.Fatalf("expected StateCompleted, got %s err=%s", finalRec.State, finalRec.ErrorMessage)
	}
	if finalRec.Result.TraceParent != wantTrace {
		t.Fatalf("TraceParent lost on CompleteRun: got %q want %q", finalRec.Result.TraceParent, wantTrace)
	}

	runSegs, err := store.ListRunSegments(t.Context(), "ws-seq", "run-seq")
	if err != nil || len(runSegs) != 3 {
		t.Fatalf("expected 3 segments across n1(seg0,seg1)+n2(seg0), got %+v err=%v", runSegs, err)
	}
	n1Segs, _ := store.ListSegments(t.Context(), "ws-seq", "run-seq", "n1", 1)
	if len(n1Segs) != 2 || n1Segs[0].SegIndex != 0 || n1Segs[1].SegIndex != 1 {
		t.Fatalf("expected n1 segments at SegIndex 0 & 1, got %+v", n1Segs)
	}
	n2Segs, _ := store.ListSegments(t.Context(), "ws-seq", "run-seq", "n2", 1)
	if len(n2Segs) != 1 || n2Segs[0].SeqStart <= n1Segs[1].SeqEnd {
		t.Fatalf("expected n2 monotonic SeqStart > n1 SeqEnd (%d), got %+v", n1Segs[1].SeqEnd, n2Segs)
	}
	if store.checkpointSaves.Load() == 0 {
		t.Fatal("expected at least one SaveCheckpoint call")
	}
}

type leaseLostStore struct {
	managed.Store
	started *atomic.Bool
}

func (s leaseLostStore) RenewLease(context.Context, string, string, string, uint64, time.Time) error {
	if s.started != nil && !s.started.Load() {
		return nil
	}
	return managed.ErrLeaseLost
}

func TestOrchestratorLeaseLostCancelsRunContext(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-lease", TemplateID: "tpl"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	var started atomic.Bool
	cancelled := make(chan struct{})
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:          pool,
		Store:         leaseLostStore{Store: managed.NewMemoryStore(), started: &started},
		Blobs:         transcriptstore.NewMemoryBlobSink(),
		LeaseDuration: 150 * time.Millisecond, // tick interval = max(150ms/3, 50ms) = 50ms
		NodeExecutor: func(ctx context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, _ managed.NodeSpec) (managed.NodeResult, error) {
			started.Store(true)
			<-ctx.Done()
			close(cancelled)
			return managed.NodeResult{State: string(managed.StateFailed), Error: ctx.Err().Error()}, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	if _, err := orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-lease-lost", Domain: managed.DomainTask, ClusterID: "c1",
		Nodes: []managed.NodeSpec{{ID: "n1"}},
	}); err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := orch.ProcessOne(t.Context())
		done <- err
	}()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected runCtx canceled promptly on ErrLeaseLost")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("expected ProcessOne to return after lease cancellation")
	}
}

func TestLiveHubSubscribeCancelClosesCleanly(t *testing.T) {
	t.Parallel()

	hub := managed.NewLiveHub(4)
	ctx, cancel := context.WithCancel(t.Context())
	ch, cleanup := hub.Subscribe(ctx, "ws", "run-sub", 0)
	hub.Publish(managed.LiveEvent{WorkspaceID: "ws", RunID: "run-sub", Seq: 1, Kind: "acp.frame"})
	ev := <-ch
	if ev.Seq != 1 {
		t.Fatalf("unexpected event: %+v", ev)
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("expected subscriber channel closed after context cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected AfterFunc auto-detach on context cancel")
	}
	cleanup()
}
