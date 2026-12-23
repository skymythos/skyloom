package managed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestCleanupRunSandboxSkipsStaleWriterEpoch(t *testing.T) {
	t.Parallel()
	var deleteCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sbx-live" {
			deleteCalls.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-c1", DefaultTemplate: "tpl-1", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	store := NewMemoryStore()
	orch, err := NewOrchestrator(Config{Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink()})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	spec := RunSpec{
		WorkspaceID: "ws", RunID: "run-epoch-1", Domain: DomainAutomation, ClusterID: "e2b-c1",
		Nodes: []NodeSpec{{ID: "n1", Prompt: "ok"}},
	}
	if _, _, err := store.CreateOrGetRun(t.Context(), spec); err != nil {
		t.Fatalf("CreateOrGetRun: %v", err)
	}
	now := time.Now().UTC()
	claimed, found, err := store.ClaimNextRun(t.Context(), "worker-1", time.Minute, now)
	if err != nil || !found {
		t.Fatalf("ClaimNextRun: found=%v err=%v", found, err)
	}
	if err := store.ParkWaitingRun(t.Context(), "ws", "run-epoch-1", claimed.WriterEpoch, "sbx-live", nil); err != nil {
		t.Fatalf("ParkWaitingRun: %v", err)
	}
	if _, woke, err := store.ResumeWaitingRun(t.Context(), "ws", "run-epoch-1", "approved"); err != nil || !woke {
		t.Fatalf("ResumeWaitingRun: woke=%v err=%v", woke, err)
	}
	resumed, found, err := store.ClaimNextRun(t.Context(), "worker-2", time.Minute, now.Add(time.Second))
	if err != nil || !found || resumed.WriterEpoch <= claimed.WriterEpoch {
		t.Fatalf("second ClaimNextRun: found=%v rec=%+v err=%v", found, resumed, err)
	}

	// Old goroutine holding stale writerEpoch MUST NOT delete the live resumed sandbox.
	orch.cleanupRunSandbox(t.Context(), "e2b-c1", "sbx-live", "ws", "run-epoch-1", claimed.WriterEpoch, false)
	if got := deleteCalls.Load(); got != 0 {
		t.Fatalf("stale cleanup deleted live sandbox %d times, want 0", got)
	}

	orch.cleanupRunSandbox(t.Context(), "e2b-c1", "sbx-live", "ws", "run-epoch-1", resumed.WriterEpoch, false)
	if deleteCalls.Load() != 0 {
		t.Fatal("running sandbox deleted before state transition")
	}
	if err := store.CompleteRun(t.Context(), "ws", "run-epoch-1", resumed.WriterEpoch, resumed.Result); err != nil {
		t.Fatal(err)
	}
	orch.cleanupRunSandbox(t.Context(), "e2b-c1", "sbx-live", "ws", "run-epoch-1", resumed.WriterEpoch, false)
	if got := deleteCalls.Load(); got != 1 {
		t.Fatalf("current epoch cleanup deleteCalls = %d, want 1", got)
	}
}

func TestParkSandboxAndPersistSkipsDeleteOnCASLoss(t *testing.T) {
	t.Parallel()
	var deleteCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-cas", TemplateID: "tpl-1"})
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sbx-cas":
			deleteCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-c2", DefaultTemplate: "tpl-1", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	orch, err := NewOrchestrator(Config{Pool: pool, Store: NewMemoryStore(), Blobs: transcriptstore.NewMemoryBlobSink()})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	// When persist fails (e.g. ErrLeaseLost on writer_epoch CAS), old sandbox MUST NOT be deleted.
	err = orch.parkSandboxAndPersist(t.Context(), "e2b-c2", "sbx-cas", func(ref string) error {
		if ref != "" {
			t.Fatalf("expected empty sandboxRef for non-pause provider, got %q", ref)
		}
		return ErrLeaseLost
	})
	if !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("err = %v, want ErrLeaseLost", err)
	}
	if got := deleteCalls.Load(); got != 0 {
		t.Fatalf("expected 0 deletes when persist fails with ErrLeaseLost, got %d", got)
	}

	// When persist succeeds, old sandbox IS recycled.
	if err := orch.parkSandboxAndPersist(t.Context(), "e2b-c2", "sbx-cas", func(string) error { return nil }); err != nil {
		t.Fatalf("parkSandboxAndPersist success path: %v", err)
	}
	if got := deleteCalls.Load(); got != 1 {
		t.Fatalf("expected 1 delete after persist succeeds, got %d", got)
	}
}

func TestUploadResumeBundleFailurePropagatesError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-c3", DefaultTemplate: "tpl-1", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	client, _, err := pool.Client("e2b-c3")
	if err != nil {
		t.Fatalf("Client: %v", err)
	}
	orch, err := NewOrchestrator(Config{Pool: pool, Store: NewMemoryStore(), Blobs: transcriptstore.NewMemoryBlobSink()})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	rec := RunRecord{
		WorkspaceID: "ws", RunID: "run-snap-fail", WriterEpoch: 1,
		Spec: RunSpec{Git: &GitSpec{RepositoryURL: "https://example.invalid/repo.git", WorkspacePath: "/workspace/repo"}},
	}
	target := pool.ResolveEnvdTarget(t.Context(), "e2b-c3", "sbx-snap")
	if _, err := uploadResumeBundleIfNeeded(context.Background(), orch, client, target, rec); err == nil {
		t.Fatal("expected bundle upload error instead of silent swallow")
	}
}
