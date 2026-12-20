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
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestPerNodeSessionAndPIDIsolationAcrossDAGAndParkResume(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var startTags []string
	var connectCalls int
	eventsCh := make(chan []byte, 16)
	sigCh := make(chan struct{}, 8)
	stopHandlers := make(chan struct{})

	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-iso", TemplateID: "tpl"})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-iso/pause":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-iso/connect":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-iso", TemplateID: "tpl"})
		case r.URL.Path == "/files":
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/process.Process/Connect":
			mu.Lock()
			connectCalls++
			mu.Unlock()
			streamShimFrames(t, w, r, eventsCh, sigCh, stopHandlers)
		case r.URL.Path == "/process.Process/Start":
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			var req e2bclient.StartProcessRequest
			if n > 5 {
				_ = json.Unmarshal(buf[5:n], &req)
			}
			mu.Lock()
			startTags = append(startTags, req.Tag)
			mu.Unlock()
			streamShimFrames(t, w, r, eventsCh, sigCh, stopHandlers)
		case r.URL.Path == "/process.Process/SendSignal":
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

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{
			APIURL:        acpSrv.URL,
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: acpSrv.Listener.Addr().String(),
			Capabilities:  e2bclient.Capabilities{SupportsPauseResume: true},
		},
	})
	store := managed.NewMemoryStore()
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink(),
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-iso", RunID: "run-iso", Domain: managed.DomainTask, ClusterID: "c1",
		Nodes: []managed.NodeSpec{
			{ID: "n1", RuntimeID: "codex", Prompt: "first"},
			{ID: "n2", DependsOn: []string{"n1"}, RuntimeID: "codex", Prompt: "second", AwaitApproval: true},
		},
	})
	if err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	if claimed, pErr := orch.ProcessOne(t.Context()); !claimed || pErr != nil {
		t.Fatalf("ProcessOne #1 claimed=%v err=%v", claimed, pErr)
	}
	waiting, _ := orch.GetRun(t.Context(), "ws-iso", "run-iso")
	if waiting.State != managed.StateWaiting {
		t.Fatalf("expected StateWaiting at n2 approval gate, got %s", waiting.State)
	}
	if _, woke, err := orch.ResumeWithInput(t.Context(), "ws-iso", "run-iso", "approved"); err != nil || !woke {
		t.Fatalf("ResumeWithInput woke=%v err=%v", woke, err)
	}
	if claimed, pErr := orch.ProcessOne(t.Context()); !claimed || pErr != nil {
		t.Fatalf("ProcessOne #2 claimed=%v err=%v", claimed, pErr)
	}
	done, _ := orch.GetRun(t.Context(), "ws-iso", "run-iso")
	if done.State != managed.StateCompleted {
		t.Fatalf("expected StateCompleted, got %s err=%s", done.State, done.ErrorMessage)
	}

	mu.Lock()
	gotConnects := connectCalls
	gotTags := append([]string(nil), startTags...)
	mu.Unlock()
	if gotConnects != 0 {
		t.Fatalf("expected n2/resumed nodes not to reconnect to finished n1 shim PID, connectCalls=%d", gotConnects)
	}
	if len(gotTags) != 3 {
		t.Fatalf("expected 3 fresh shim starts (n1, n2 pre-approval, n2 resumed), got %+v", gotTags)
	}
	if done.Result.NodeSessions["n1"].ACPSessionID == "" || done.Result.NodeSessions["n2"].ACPSessionID == "" {
		t.Fatalf("expected per-node sessions recorded, got %+v", done.Result.NodeSessions)
	}
	if done.Result.NodeSessions["n1"].ShimPID != 0 || done.Result.NodeSessions["n2"].ShimPID != 0 {
		t.Fatalf("expected finished node shim PIDs cleared, got %+v", done.Result.NodeSessions)
	}
}

func TestSharedWorkDirSerializationAndDistinctWorkDirParallelism(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-wd","templateID":"tpl"}`))
		case r.URL.Path == "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tpl", ClientConfig: e2bclient.Config{
			APIURL: srv.URL, SandboxDomain: "e2b.local", DataScheme: "http", DataProxyAddr: srv.Listener.Addr().String(),
		},
	})

	// 1) Shared Git repository root serializes independent nodes even when Parallelism=4.
	var activeShared, maxShared atomic.Int32
	orchShared, err := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: managed.NewMemoryStore(), Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			cur := activeShared.Add(1)
			updateMax(&maxShared, cur)
			time.Sleep(25 * time.Millisecond)
			activeShared.Add(-1)
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted)}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator shared: %v", err)
	}
	_, _ = orchShared.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-wd", RunID: "run-shared", Domain: managed.DomainTask, ClusterID: "c1", Parallelism: 4,
		Git: &managed.GitSpec{RepositoryURL: "https://git.example/repo.git", WorkspacePath: "/workspace/repo"},
		Nodes: []managed.NodeSpec{
			{ID: "a", WorkDir: "/workspace/repo"},
			{ID: "b", WorkDir: "/workspace/repo/pkg/sub"},
		},
	})
	if claimed, pErr := orchShared.ProcessOne(t.Context()); !claimed || pErr != nil {
		t.Fatalf("ProcessOne shared claimed=%v err=%v", claimed, pErr)
	}
	if maxShared.Load() != 1 {
		t.Fatalf("expected max concurrency 1 on shared git workspace, got %d", maxShared.Load())
	}

	// 2) Distinct WorkDirs without Git repo execute genuinely in parallel.
	var activeDistinct, maxDistinct atomic.Int32
	bothEntered := make(chan struct{})
	var arrived atomic.Int32
	orchDistinct, err := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: managed.NewMemoryStore(), Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(ctx context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			cur := activeDistinct.Add(1)
			updateMax(&maxDistinct, cur)
			if arrived.Add(1) == 2 {
				close(bothEntered)
			}
			select {
			case <-bothEntered:
			case <-time.After(time.Second):
				t.Errorf("distinct workdirs did not overlap concurrently")
			case <-ctx.Done():
			}
			activeDistinct.Add(-1)
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted)}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator distinct: %v", err)
	}
	_, _ = orchDistinct.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-wd", RunID: "run-distinct", Domain: managed.DomainTask, ClusterID: "c1", Parallelism: 4,
		Nodes: []managed.NodeSpec{
			{ID: "alpha", WorkDir: "/workspace/alpha"},
			{ID: "beta", WorkDir: "/workspace/beta"},
		},
	})
	if claimed, pErr := orchDistinct.ProcessOne(t.Context()); !claimed || pErr != nil {
		t.Fatalf("ProcessOne distinct claimed=%v err=%v", claimed, pErr)
	}
	if maxDistinct.Load() != 2 {
		t.Fatalf("expected max concurrency 2 for distinct workdirs, got %d", maxDistinct.Load())
	}
}

func updateMax(target *atomic.Int32, val int32) {
	for {
		cur := target.Load()
		if val <= cur || target.CompareAndSwap(cur, val) {
			return
		}
	}
}
