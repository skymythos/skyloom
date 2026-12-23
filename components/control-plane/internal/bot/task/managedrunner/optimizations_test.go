package managedrunner_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestClientReplaysListRunSegmentsProjectsAttemptsAndCleansTmpArchives(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var cmds []string
	failShell := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodGet && r.URL.Path == "/files":
			_, _ = w.Write([]byte("tar-archive-bytes"))
		case r.Method == http.MethodPut || (r.Method == http.MethodPost && r.URL.Path == "/files"):
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/process.Process/Start":
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			var req e2bclient.StartProcessRequest
			if n > 5 {
				_ = json.Unmarshal(buf[5:n], &req)
			}
			mu.Lock()
			cmds = append(cmds, req.Process.Cmd+" "+strings.Join(req.Process.Args, " "))
			shouldFail := failShell && req.Process.Cmd == "sh"
			mu.Unlock()

			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			if shouldFail {
				writeRunnerFrame(w, map[string]any{"data": map[string]any{"stderr": []byte("tar disk full\n")}})
				writeRunnerFrame(w, map[string]any{"end": map[string]any{"exitCode": 2, "exited": true}})
				return
			}
			writeRunnerFrame(w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-task-pool",
		ClientConfig: e2bclient.Config{
			APIURL:        srv.URL,
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: strings.TrimPrefix(srv.URL, "http://"),
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	store := managed.NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: store, Blobs: blobs,
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	client, err := managedrunner.NewClient(managedrunner.ClientConfig{
		Pool: pool, Orchestrator: orch, ClusterID: "e2b-task-pool", SandboxID: "sbx-1",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	// 1) Multi-node + rework attempt segment replay and Attempt projection.
	spec := managed.RunSpec{
		WorkspaceID: "ws-opt",
		RunID:       "task-opt",
		Domain:      managed.DomainTask,
		ClusterID:   "e2b-task-pool",
		Nodes:       []managed.NodeSpec{{ID: "n1"}, {ID: "n2"}},
	}
	if _, _, err := store.CreateOrGetRun(t.Context(), spec); err != nil {
		t.Fatalf("CreateOrGetRun: %v", err)
	}
	rec, ok, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("ClaimNextRun ok=%v err=%v", ok, err)
	}
	commitSeg := func(nodeID string, attempt int, seq uint64, line string) {
		t.Helper()
		w, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
			Key: transcriptstore.CorrelationKey{
				WorkspaceID: "ws-opt", RunID: "task-opt", NodeID: nodeID, Attempt: attempt, WriterEpoch: rec.WriterEpoch,
			},
			BlobSink: blobs, IndexStore: store, StartSeq: seq - 1,
		})
		if err != nil {
			t.Fatalf("NewStreamWriter: %v", err)
		}
		if _, err := w.Append(t.Context(), transcriptstore.EventRecord{
			Seq: seq, Kind: "acp.frame", Payload: []byte(`{"line":"` + line + `"}`),
		}); err != nil {
			t.Fatalf("Append: %v", err)
		}
		if err := w.Close(t.Context()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
	commitSeg("n1", 1, 1, "from-n1")
	commitSeg("n2", 2, 2, "from-n2-attempt2")

	if err := store.CompleteRun(t.Context(), "ws-opt", "task-opt", rec.WriterEpoch, managed.RunResult{
		NodeAttempts: map[string]int{"n1": 1, "n2": 2},
		Nodes: map[string]managed.NodeResult{
			"n1": {NodeID: "n1", Attempt: 1, State: string(managed.StateCompleted)},
			"n2": {NodeID: "n2", Attempt: 2, State: string(managed.StateCompleted)},
		},
	}); err != nil {
		t.Fatalf("CompleteRun: %v", err)
	}

	exec, err := client.GetExecution(t.Context(), runnerport.ExecutionScope{WorkspaceID: "ws-opt", TaskID: "task-opt"})
	if err != nil {
		t.Fatalf("GetExecution: %v", err)
	}
	if len(exec.WorkNodes) != 2 || exec.WorkNodes[0].Attempt != 1 || exec.WorkNodes[1].Attempt != 2 {
		t.Fatalf("unexpected projected WorkNode attempts: %+v", exec.WorkNodes)
	}

	sub, err := client.WatchExecution(t.Context(), runnerport.WatchExecutionRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-opt", TaskID: "task-opt"},
	})
	if err != nil {
		t.Fatalf("WatchExecution: %v", err)
	}
	var gotEvents []runnerport.Event
	for ev := range sub.Events {
		gotEvents = append(gotEvents, ev)
	}
	if len(gotEvents) != 3 || gotEvents[0].WorkNodeID != "n1" || gotEvents[1].WorkNodeID != "n2" || gotEvents[1].Attempt != 2 {
		t.Fatalf("unexpected replayed watch events: %+v", gotEvents)
	}

	// 2) ExportRuntime / ImportRuntime cleanup + stderr propagation.
	exp, err := client.ExportRuntime(t.Context(), runnerport.ExportRuntimeRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-opt", TaskID: "task-opt"},
		SnapshotID:     "s1",
	})
	if err != nil {
		t.Fatalf("ExportRuntime: %v", err)
	}
	_ = exp.Body.Close()
	if _, err := client.ImportRuntime(t.Context(), runnerport.ImportRuntimeRequest{
		SourceManifest: exp.Manifest,
		Body:           bytes.NewBufferString("tar"),
	}); err != nil {
		t.Fatalf("ImportRuntime: %v", err)
	}

	mu.Lock()
	failShell = true
	mu.Unlock()
	if _, err := client.ExportRuntime(t.Context(), runnerport.ExportRuntimeRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-opt", TaskID: "task-opt"},
	}); err == nil || !strings.Contains(err.Error(), "tar disk full") {
		t.Fatalf("expected stderr included on shell failure, got %v", err)
	}

	mu.Lock()
	joined := strings.Join(cmds, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "rm -f /tmp/fusion-runtime-export.tar.gz") ||
		!strings.Contains(joined, "rm -f /tmp/fusion-runtime-import.tar.gz") {
		t.Fatalf("expected /tmp archive cleanup commands, got:\n%s", joined)
	}
}

func TestClientKWayMergeReplayInterleavedSeqAndProviderEvictsDeletedSandbox(t *testing.T) {
	t.Parallel()

	var deletedFromCluster bool
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		isDeleted := deletedFromCluster
		mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-evict", TemplateID: "tpl"})
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes/sbx-evict":
			if isDeleted {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(e2bclient.SandboxInfo{SandboxID: "sbx-evict", State: e2bclient.StateRunning})
		case r.Method == http.MethodPost && r.URL.Path == "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeRunnerFrame(w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		case r.Method == http.MethodGet && r.URL.Path == "/files":
			_, _ = w.Write([]byte("streamed-export-data"))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-merge", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{APIURL: srv.URL, SandboxDomain: "e2b.local", DataScheme: "http", DataProxyAddr: strings.TrimPrefix(srv.URL, "http://")},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	store := managed.NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()
	orch, _ := managed.NewOrchestrator(managed.Config{Pool: pool, Store: store, Blobs: blobs})
	client, _ := managedrunner.NewClient(managedrunner.ClientConfig{
		Pool: pool, Orchestrator: orch, ClusterID: "e2b-merge", SandboxID: "sbx-evict",
	})
	defer func() { _ = client.Close() }()

	spec := managed.RunSpec{
		WorkspaceID: "ws-m", RunID: "task-m", Domain: managed.DomainTask, ClusterID: "e2b-merge",
		Nodes: []managed.NodeSpec{{ID: "n1"}, {ID: "n2"}},
	}
	_, _, _ = store.CreateOrGetRun(t.Context(), spec)
	rec, _, _ := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())

	writeSeqs := func(nodeID string, seqs []uint64) {
		w, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
			Key:               transcriptstore.CorrelationKey{WorkspaceID: "ws-m", RunID: "task-m", NodeID: nodeID, Attempt: 1, WriterEpoch: rec.WriterEpoch},
			BlobSink:          blobs,
			IndexStore:        store,
			StartSeq:          0,
			AllowMonotonicSeq: true,
		})
		if err != nil {
			t.Fatalf("NewStreamWriter %s: %v", nodeID, err)
		}
		for _, seq := range seqs {
			if _, err := w.Append(t.Context(), transcriptstore.EventRecord{
				Seq: seq, Kind: "acp.frame", Payload: []byte(`{"node":"` + nodeID + `"}`),
			}); err != nil {
				t.Fatalf("Append %s seq %d: %v", nodeID, seq, err)
			}
		}
		_ = w.Close(t.Context())
	}
	writeSeqs("n1", []uint64{1, 3, 5})
	writeSeqs("n2", []uint64{2, 4, 6})
	_ = store.CompleteRun(t.Context(), "ws-m", "task-m", rec.WriterEpoch, managed.RunResult{})

	sub, err := client.WatchExecution(t.Context(), runnerport.WatchExecutionRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-m", TaskID: "task-m"},
	})
	if err != nil {
		t.Fatalf("WatchExecution: %v", err)
	}
	var seqs []uint64
	var nodes []string
	for ev := range sub.Events {
		if ev.Type == runnerport.EventAgentSession {
			seqs = append(seqs, ev.Sequence)
			nodes = append(nodes, ev.WorkNodeID)
		}
	}
	wantSeqs := []uint64{1, 2, 3, 4, 5, 6}
	wantNodes := []string{"n1", "n2", "n1", "n2", "n1", "n2"}
	for i := range wantSeqs {
		if len(seqs) != len(wantSeqs) || seqs[i] != wantSeqs[i] || nodes[i] != wantNodes[i] {
			t.Fatalf("k-way merge mismatch got seqs=%v nodes=%v", seqs, nodes)
		}
	}

	// Verify streaming ExportRuntime reads full body and Empty ImportRuntime skips upload.
	exp, err := client.ExportRuntime(t.Context(), runnerport.ExportRuntimeRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-m", TaskID: "task-m"},
	})
	if err != nil {
		t.Fatalf("ExportRuntime: %v", err)
	}
	gotBody, err := io.ReadAll(exp.Body)
	_ = exp.Body.Close()
	if err != nil || string(gotBody) != "streamed-export-data" {
		t.Fatalf("ExportRuntime stream = %q err=%v", string(gotBody), err)
	}
	if _, err := client.ImportRuntime(t.Context(), runnerport.ImportRuntimeRequest{
		SourceManifest: exp.Manifest,
		Body:           bytes.NewReader(nil),
	}); err != nil {
		t.Fatalf("empty ImportRuntime: %v", err)
	}

	// Verify Provider evicts handle on 404.
	prov, err := managedrunner.NewProvider(pool, "e2b-merge")
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	handle, err := prov.Create(t.Context(), sandbox.SandboxSpec{WorkspaceID: "ws-m", TaskID: "task-m", SandboxID: "logical-1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	mu.Lock()
	deletedFromCluster = true
	mu.Unlock()
	if _, err := prov.Get(t.Context(), handle); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("expected sandbox.ErrNotFound after delete, got %v", err)
	}
	handles, _ := prov.List(t.Context())
	if len(handles) != 0 {
		t.Fatalf("expected stale handle evicted on 404, got %+v", handles)
	}
}
