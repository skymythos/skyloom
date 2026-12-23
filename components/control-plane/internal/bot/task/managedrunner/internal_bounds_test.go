package managedrunner

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestClientUnregistersCompletedSubscriptionsAndBoundsTaskMaps(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "c1", ClientConfig: e2bclient.Config{APIURL: srv.URL}})
	store := managed.NewMemoryStore()
	orch, _ := managed.NewOrchestrator(managed.Config{Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink()})
	client, err := NewClient(ClientConfig{Pool: pool, Orchestrator: orch, ClusterID: "c1", SandboxID: "sb-1"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "task-done", Domain: managed.DomainTask, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "n1"}},
	})
	rec, _, _ := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	_ = store.CompleteRun(t.Context(), "ws", "task-done", rec.WriterEpoch, managed.RunResult{})

	for range 5 {
		sub, err := client.WatchExecution(t.Context(), runnerport.WatchExecutionRequest{
			ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws", TaskID: "task-done"},
		})
		if err != nil {
			t.Fatalf("WatchExecution: %v", err)
		}
		for range sub.Events {
		}
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
waitSubsDrained:
	for {
		client.cancelMu.Lock()
		remaining := len(client.subs)
		client.cancelMu.Unlock()
		if remaining == 0 {
			break waitSubsDrained
		}
		select {
		case <-deadline.C:
			break waitSubsDrained
		case <-ticker.C:
		}
	}
	client.cancelMu.Lock()
	remaining := len(client.subs)
	client.cancelMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected subs map empty after streams finished, got %d", remaining)
	}

	client.mu.Lock()
	for i := range maxTrackedClientTasks + 25 {
		id := fmt.Sprintf("task-%d", i)
		client.trackTaskLocked(id, runnerport.ExecutionScope{WorkspaceID: "ws", TaskID: id}, &managed.GitSpec{WorkspacePath: "/work"})
	}
	clientCount := len(client.scopes)
	client.mu.Unlock()
	if clientCount != maxTrackedClientTasks {
		t.Fatalf("expected scopes bounded at %d, got %d", maxTrackedClientTasks, clientCount)
	}

	prov, _ := NewProvider(pool, "c1")
	prov.mu.Lock()
	for i := range maxCachedProviderHandles + 25 {
		prov.putHandleLocked(sandbox.Handle{ID: fmt.Sprintf("h-%d", i)})
	}
	provCount := len(prov.handles)
	prov.mu.Unlock()
	if provCount != maxCachedProviderHandles {
		t.Fatalf("expected provider handles bounded at %d, got %d", maxCachedProviderHandles, provCount)
	}
}
