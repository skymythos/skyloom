package managed_test

import (
	"context"
	"encoding/json"
	"errors"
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

func TestOrchestratorExecutesDAGParksIdleSandboxesAndWakesParent(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var pausedIDs, deletedIDs, execOrder []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			var req e2bclient.CreateRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode CreateRequest: %v", err)
			}
			if req.Secure == nil || !*req.Secure {
				t.Errorf("expected CreateRequest.Secure=true, got %v", req.Secure)
			}
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-1", TemplateID: "tpl-auto"})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-1/pause":
			mu.Lock()
			pausedIDs = append(pausedIDs, "sbx-1")
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sbx-1":
			mu.Lock()
			deletedIDs = append(deletedIDs, "sbx-1")
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-1/connect":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-1", TemplateID: "tpl-auto"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(
		e2bpool.ClusterConfig{
			ClusterID:       "e2b-pausable",
			DefaultTemplate: "tpl-auto",
			ClientConfig:    e2bclient.Config{APIURL: srv.URL, Capabilities: e2bclient.Capabilities{SupportsPauseResume: true}},
		},
		e2bpool.ClusterConfig{
			ClusterID:       "e2b-kruise",
			DefaultTemplate: "tpl-auto",
			ClientConfig:    e2bclient.Config{APIURL: srv.URL, Capabilities: e2bclient.Capabilities{SupportsPauseResume: false}},
		},
	)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	store := managed.NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()

	var parkOnce sync.Once
	var orch *managed.Orchestrator
	orch, err = managed.NewOrchestrator(managed.Config{
		Pool:  pool,
		Store: store,
		Blobs: blobs,
		NodeExecutor: func(ctx context.Context, rec managed.RunRecord, client *e2bclient.Client, target e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			mu.Lock()
			execOrder = append(execOrder, node.ID)
			mu.Unlock()
			if node.ID == "wait-step" {
				parked := false
				parkOnce.Do(func() {
					parked = true
					_, _ = orch.ParkForChildTask(ctx, rec, node.ID, 1, "idem-wait", "child-task-99", map[string]dagengine.State{"wait-step": dagengine.Succeeded})
				})
				if parked {
					return managed.NodeResult{NodeID: node.ID, State: string(managed.StateWaiting)}, nil
				}
			}
			_ = store.SaveCheckpoint(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, managed.Checkpoint{
				SandboxID:          rec.SandboxID,
				SandboxIncarnation: rec.SandboxIncarnation,
				ACPSessionID:       "sess-" + node.ID,
				CursorSeq:          42,
			})
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted), ACPSessionID: "sess-" + node.ID, OutputText: "ok-" + node.ID}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	// Test pausable cluster: parent parks and sandbox pauses without deletion until resume completes.
	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-pause", Domain: managed.DomainAutomation, ClusterID: "e2b-pausable",
		Nodes: []managed.NodeSpec{{ID: "wait-step"}, {ID: "after-wait", DependsOn: []string{"wait-step"}}},
	})
	if err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	if processed, err := orch.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("first ProcessOne = %v processed=%v", err, processed)
	}
	waitingRun, err := orch.GetRun(t.Context(), "ws", "run-pause")
	if err != nil || waitingRun.State != managed.StateWaiting || waitingRun.SandboxID != "sbx-1" {
		t.Fatalf("expected StateWaiting with paused sandbox kept, got %#v err=%v", waitingRun, err)
	}

	if _, woke, err := orch.WakeChildTask(t.Context(), "child-task-99", managed.InvocationCompleted, []byte(`{"done":true}`)); err != nil || !woke {
		t.Fatalf("WakeChildTask = woke=%v err=%v", woke, err)
	}
	if processed, err := orch.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("resumed ProcessOne = %v processed=%v", err, processed)
	}
	doneRun, err := orch.GetRun(t.Context(), "ws", "run-pause")
	if err != nil || doneRun.State != managed.StateCompleted || doneRun.Result.Nodes["wait-step"].OutputText != `{"done":true}` || doneRun.Result.Nodes["after-wait"].OutputText != "ok-after-wait" {
		t.Fatalf("expected resumed completion of after-wait, got %#v err=%v", doneRun, err)
	}
	if doneRun.SandboxIncarnation < 1 || doneRun.ACPSessionID != "sess-after-wait" || doneRun.CursorSeq != 42 {
		t.Fatalf("expected SandboxIncarnation>=1, ACPSessionID=sess-after-wait, CursorSeq=42, got %#v", doneRun)
	}

	// Test non-pausable cluster (OpenKruise): parking deletes idle sandbox immediately (sandboxID="").
	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-kruise", Domain: managed.DomainAutomation, ClusterID: "e2b-kruise",
		Nodes: []managed.NodeSpec{{ID: "step-x"}},
	})
	if err != nil {
		t.Fatalf("SubmitRun kruise: %v", err)
	}
	claimed, ok, _ := store.ClaimNextRun(t.Context(), "test-w", time.Minute, time.Now().UTC())
	if !ok {
		t.Fatal("expected ClaimNextRun")
	}
	claimed.SandboxID = "sbx-1"
	if _, err := orch.ParkForChildTask(t.Context(), claimed, "step-x", 1, "idem-kruise", "child-2", nil); err != nil {
		t.Fatalf("ParkForChildTask kruise: %v", err)
	}
	kruiseRun, _ := orch.GetRun(t.Context(), "ws", "run-kruise")
	if kruiseRun.State != managed.StateWaiting || kruiseRun.SandboxID != "" {
		t.Fatalf("expected non-pausable sandbox deleted on park, got %#v", kruiseRun)
	}

	if canceled, err := orch.CancelRun(t.Context(), "ws", "run-kruise", "abort"); err != nil || canceled.State != managed.StateCanceled {
		t.Fatalf("CancelRun = %#v err=%v", canceled, err)
	}

	if err := orch.Store().CompleteRun(t.Context(), "ws", "run-kruise", 999, managed.RunResult{}); err == nil {
		t.Fatal("expected epoch conflict error on CompleteRun")
	}
	if _, woke, err := orch.WakeChildTask(t.Context(), "unknown-task", managed.InvocationFailed, nil); err == nil || woke {
		t.Fatalf("expected error waking unknown child task, got woke=%v err=%v", woke, err)
	}

	// Test Start / Stop bounded worker pool loop completes a queued CommandOverride run.
	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-pool", Domain: managed.DomainTask, ClusterID: "e2b-kruise",
		Nodes: []managed.NodeSpec{{ID: "s1", CommandOverride: []string{"echo", "ok"}}},
	})
	if err != nil {
		t.Fatalf("SubmitRun pool: %v", err)
	}
	orch.Start(t.Context())
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
waitLoop:
	for {
		r, gErr := orch.GetRun(t.Context(), "ws", "run-pool")
		if gErr == nil && r.State == managed.StateCompleted {
			break
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			break waitLoop
		}
	}
	orch.Stop()
	poolRun, _ := orch.GetRun(t.Context(), "ws", "run-pool")
	if poolRun.State != managed.StateCompleted {
		t.Fatalf("expected worker pool to complete run-pool, got %#v", poolRun)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(pausedIDs) != 1 || len(deletedIDs) == 0 || len(execOrder) < 2 {
		t.Fatalf("paused=%v deleted=%v order=%v", pausedIDs, deletedIDs, execOrder)
	}
}

func TestOrchestratorEnsureSandboxIdempotentRecovery(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var createdCount, connectedReused, deletedOtherWriter int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{
				{
					SandboxID: "sbx-other-writer",
					State:     e2bclient.StateRunning,
					Metadata: map[string]string{
						"fusion.installation_id": "inst-idemp",
						"fusion.run_id":          "run-recover",
						"fusion.incarnation":     "3",
						"fusion.workspace_id":    "ws", "fusion.writer_epoch": "4",
					},
				},
				{
					SandboxID: "sbx-existing-1",
					State:     e2bclient.StateRunning,
					Metadata: map[string]string{
						"fusion.installation_id": "inst-idemp",
						"fusion.run_id":          "run-recover",
						"fusion.incarnation":     "1",
						"fusion.workspace_id":    "ws", "fusion.writer_epoch": "2",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			mu.Lock()
			createdCount++
			mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sbx-other-writer":
			mu.Lock()
			deletedOtherWriter++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-existing-1/connect":
			mu.Lock()
			connectedReused++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-existing-1", TemplateID: "tpl-auto"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "e2b-task",
		DefaultTemplate: "tpl-auto",
		ClientConfig:    e2bclient.Config{APIURL: srv.URL},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:           pool,
		Store:          managed.NewMemoryStore(),
		Blobs:          transcriptstore.NewMemoryBlobSink(),
		InstallationID: "inst-idemp",
		NodeExecutor: func(_ context.Context, rec managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted), OutputText: rec.SandboxID}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	if _, err := orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-recover", Domain: managed.DomainTask, ClusterID: "e2b-task",
		Nodes: []managed.NodeSpec{{ID: "step-1"}},
	}); err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	if processed, err := orch.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("ProcessOne = %v processed=%v", err, processed)
	}
	got, _ := orch.GetRun(t.Context(), "ws", "run-recover")
	if got.State != managed.StateCompleted || got.Result.Nodes["step-1"].OutputText != "sbx-existing-1" {
		t.Fatalf("expected idempotent reconnect to sbx-existing-1, got %#v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if createdCount != 0 || connectedReused != 1 || deletedOtherWriter != 0 {
		t.Fatalf("created=%d connected=%d deletedOtherWriter=%d", createdCount, connectedReused, deletedOtherWriter)
	}
}

func TestOrchestratorFailsExplicitUnreadyTemplateWithoutFallback(t *testing.T) {
	t.Parallel()

	var createdCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/sandboxes" {
			createdCount.Add(1)
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-fallback", TemplateID: "tpl-default"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "e2b-strict",
		DefaultTemplate: "tpl-default",
		ClientConfig:    e2bclient.Config{APIURL: srv.URL},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	syncer, err := e2bpool.NewTemplateSyncer(pool, e2bpool.NewMemoryTemplateRepository())
	if err != nil {
		t.Fatalf("NewTemplateSyncer: %v", err)
	}
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:      pool,
		Templates: syncer,
		Store:     managed.NewMemoryStore(),
		Blobs:     transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted)}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	if _, err := orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws",
		RunID:       "run-unready-tpl",
		Domain:      managed.DomainSession,
		ClusterID:   "e2b-strict",
		TemplateKey: "img-ops-19",
		ImageDigest: "sha256:4b1e7c90d2a83f55c6e1b9087a4f2d19e3c5b7a1f082d46e91c3a5b7d9e07a21",
		Nodes:       []managed.NodeSpec{{ID: "agent"}},
	}); err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	if _, err := orch.ProcessOne(t.Context()); !errors.Is(err, managed.ErrInvalidSpec) {
		t.Fatalf("expected ErrInvalidSpec from ProcessOne, got err=%v", err)
	}
	got, err := orch.GetRun(t.Context(), "ws", "run-unready-tpl")
	if err != nil || got.State != managed.StateFailed {
		t.Fatalf("expected failed run without silent template fallback, got %#v err=%v", got, err)
	}
	if createdCount.Load() != 0 {
		t.Fatalf("expected zero sandbox creations on unready explicit template, got %d", createdCount.Load())
	}
}
