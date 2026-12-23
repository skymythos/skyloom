package managed_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestLivePeerSSEHandlerAndSubscription(t *testing.T) {
	t.Parallel()

	hub := managed.NewLiveHub(16)
	srv := httptest.NewServer(managed.NewLivePeerHandler(hub, "peer-secret"))
	defer srv.Close()

	if got := managed.ExtractWorkerPeerURL(managed.EncodeWorkerID("pod-2", srv.URL)); got != srv.URL {
		t.Fatalf("ExtractWorkerPeerURL = %q, want %q", got, srv.URL)
	}

	// Unauthorized returns 401.
	resp, err := http.Get(srv.URL + "/internal/managed-live?workspace_id=ws&run_id=r1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	hub.Publish(managed.LiveEvent{WorkspaceID: "ws", RunID: "r1", Seq: 1, Kind: "acp.frame", Payload: []byte(`{"line":"hi"}`), Timestamp: time.Now()})
	ch, err := managed.SubscribePeerLive(t.Context(), nil, srv.URL, "peer-secret", "ws", "r1", 0)
	if err != nil {
		t.Fatalf("SubscribePeerLive: %v", err)
	}

	hub.Publish(managed.LiveEvent{WorkspaceID: "ws", RunID: "r1", Kind: "run.terminal", Timestamp: time.Now()})

	var events []managed.LiveEvent
	for ev := range ch {
		events = append(events, ev)
	}
	if len(events) != 2 || events[0].Seq != 1 || events[1].Kind != "run.terminal" {
		t.Fatalf("unexpected peer SSE events: %#v", events)
	}
}

func TestLivePeerSSEEmitsTerminalWhenAlreadyCompletedInStore(t *testing.T) {
	t.Parallel()

	hub := managed.NewLiveHub(16)
	store := managed.NewMemoryStore()
	if _, _, err := store.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-done", RunID: "run-done", Domain: managed.DomainTask, ClusterID: "e2b-task-pool",
		Nodes: []managed.NodeSpec{{ID: "n1"}},
	}); err != nil {
		t.Fatalf("CreateOrGetRun: %v", err)
	}
	claimed, ok, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("ClaimNextRun: ok=%v err=%v", ok, err)
	}
	if err := store.CompleteRun(t.Context(), "ws-done", "run-done", claimed.WriterEpoch, managed.RunResult{}); err != nil {
		t.Fatalf("CompleteRun: %v", err)
	}

	srv := httptest.NewServer(managed.NewLivePeerHandler(hub, "peer-secret", managed.WithLivePeerStore(store)))
	defer srv.Close()

	ch, err := managed.SubscribePeerLive(t.Context(), nil, srv.URL, "peer-secret", "ws-done", "run-done", 0)
	if err != nil {
		t.Fatalf("SubscribePeerLive: %v", err)
	}
	var events []managed.LiveEvent
	for ev := range ch {
		events = append(events, ev)
	}
	if len(events) != 1 || events[0].Kind != "run.terminal" {
		t.Fatalf("expected immediate terminal fallback event, got %#v", events)
	}
}

func TestLivePeerSSEReplaysBufferedTerminalEvent(t *testing.T) {
	t.Parallel()

	hub := managed.NewLiveHub(16)
	hub.Publish(managed.LiveEvent{WorkspaceID: "ws-buf", RunID: "run-buf", Seq: 1, Kind: "acp.frame", Payload: []byte(`{"line":"done"}`), Timestamp: time.Now()})
	hub.Publish(managed.LiveEvent{WorkspaceID: "ws-buf", RunID: "run-buf", Kind: "run.terminal", Timestamp: time.Now()})

	srv := httptest.NewServer(managed.NewLivePeerHandler(hub, "peer-secret"))
	defer srv.Close()

	ch, err := managed.SubscribePeerLive(t.Context(), nil, srv.URL, "peer-secret", "ws-buf", "run-buf", 0)
	if err != nil {
		t.Fatalf("SubscribePeerLive: %v", err)
	}
	var events []managed.LiveEvent
	for ev := range ch {
		events = append(events, ev)
	}
	if len(events) != 2 || events[0].Kind != "acp.frame" || events[1].Kind != "run.terminal" {
		t.Fatalf("expected buffered acp.frame + run.terminal, got %#v", events)
	}
}

func TestLivePeerHandlerFailClosedWhenTokenEmpty(t *testing.T) {
	t.Parallel()

	hub := managed.NewLiveHub(4)
	srv := httptest.NewServer(managed.NewLivePeerHandler(hub, ""))
	defer srv.Close()

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/internal/managed-live?workspace_id=ws&run_id=r1", nil)
	req.Header.Set("Authorization", "Bearer any-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected fail-closed 401 when expected token empty, got %d", resp.StatusCode)
	}
}

func TestCrossReplicaCancelRunAbortsRemoteWorkerImmediately(t *testing.T) {
	t.Parallel()

	e2bSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-cancel","templateID":"tpl"}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer e2bSrv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl", ClientConfig: e2bclient.Config{APIURL: e2bSrv.URL},
	})
	store := managed.NewMemoryStore()
	hubB := managed.NewLiveHub(16)

	var orchB *managed.Orchestrator
	peerSrvB := httptest.NewServer(managed.NewLivePeerHandler(
		hubB,
		"peer-secret",
		managed.WithLivePeerStore(store),
		managed.WithLivePeerCancel(func(ws, id string) {
			if orchB != nil {
				orchB.CancelLocalExecution(ws, id)
			}
		}),
	))
	defer peerSrvB.Close()

	// Verify POST auth and query parameter validation on /internal/managed-live.
	unauthReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, peerSrvB.URL+"/internal/managed-live?workspace_id=ws&run_id=r1", nil)
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatalf("Do unauth POST: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauth POST, got %d", unauthResp.StatusCode)
	}
	if err := managed.NotifyPeerCancel(t.Context(), nil, peerSrvB.URL, "peer-secret", "", "r1"); err == nil {
		t.Fatal("expected 400 when workspace_id missing")
	}

	started := make(chan struct{})
	aborted := make(chan struct{})
	orchB, err = managed.NewOrchestrator(managed.Config{
		Pool:          pool,
		Store:         store,
		Blobs:         transcriptstore.NewMemoryBlobSink(),
		Live:          hubB,
		WorkerID:      managed.EncodeWorkerID("pod-b", peerSrvB.URL),
		LeaseDuration: 5 * time.Minute,
		NodeExecutor: func(ctx context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, _ managed.NodeSpec) (managed.NodeResult, error) {
			close(started)
			<-ctx.Done()
			close(aborted)
			return managed.NodeResult{State: string(managed.StateFailed), Error: ctx.Err().Error()}, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator B: %v", err)
	}

	orchA, err := managed.NewOrchestrator(managed.Config{
		Pool:          pool,
		Store:         store,
		Blobs:         transcriptstore.NewMemoryBlobSink(),
		WorkerID:      managed.EncodeWorkerID("pod-a", "http://pod-a.local"),
		SelfPeerURL:   "http://pod-a.local",
		LivePeerToken: "peer-secret",
	})
	if err != nil {
		t.Fatalf("NewOrchestrator A: %v", err)
	}

	subCh, cancelSub := hubB.Subscribe(t.Context(), "ws-x", "run-x", 0)
	defer cancelSub()

	if _, err := orchA.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-x", RunID: "run-x", Domain: managed.DomainTask, ClusterID: "c1",
		Nodes: []managed.NodeSpec{{ID: "n1"}},
	}); err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}

	procDone := make(chan error, 1)
	go func() {
		_, pErr := orchB.ProcessOne(t.Context())
		procDone <- pErr
	}()
	<-started

	rec, err := orchA.CancelRun(t.Context(), "ws-x", "run-x", "user abort")
	if err != nil || rec.State != managed.StateCanceled {
		t.Fatalf("CancelRun = %+v err=%v", rec, err)
	}

	select {
	case <-aborted:
	case <-time.After(time.Second):
		t.Fatal("remote worker execution did not abort immediately via peer cancel RPC")
	}
	select {
	case <-procDone:
	case <-time.After(time.Second):
		t.Fatal("ProcessOne did not exit after remote cancel")
	}

	var sawTerminal bool
	deadline := time.After(time.Second)
	for !sawTerminal {
		select {
		case ev := <-subCh:
			if ev.Kind == "run.terminal" {
				sawTerminal = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for run.terminal on remote LiveHub")
		}
	}
}
