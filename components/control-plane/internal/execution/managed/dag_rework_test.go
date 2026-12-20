package managed_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestOrchestratorGateKindReworkLoopReRunsUpstreamAtAttemptTwo(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-rw", TemplateID: "tmpl"})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tmpl",
		ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	store := managed.NewMemoryStore()

	var mu sync.Mutex
	var coderPrompts []string
	var coderAttempts []int
	reviewCount := 0

	orch, err := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, rec managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			attempt := max(rec.Result.NodeAttempts[node.ID], 1)
			switch node.ID {
			case "coder":
				mu.Lock()
				coderPrompts = append(coderPrompts, node.Prompt)
				coderAttempts = append(coderAttempts, attempt)
				mu.Unlock()
				return managed.NodeResult{NodeID: "coder", Attempt: attempt, State: string(managed.StateCompleted), OutputText: "code-v"}, nil
			case "reviewer":
				mu.Lock()
				reviewCount++
				pass := reviewCount >= 2
				mu.Unlock()
				verdict := `{"decision":"rework","feedback":"add missing nil check"}`
				if pass {
					verdict = `{"decision":"approve","feedback":"looks good"}`
				}
				return managed.NodeResult{
					NodeID: "reviewer", Attempt: attempt, State: string(managed.StateCompleted),
					Outputs: map[string]string{"review_gate": verdict},
				}, nil
			default:
				return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted)}, nil
			}
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	if _, err := orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-rw", RunID: "run-rw-1", Domain: managed.DomainTask, ClusterID: "c1",
		Rework: managed.ReworkPolicy{MaxReworksPerTarget: 2, MaxTotalReworks: 2},
		Nodes: []managed.NodeSpec{
			{ID: "coder", Prompt: "write feature"},
			{
				ID: "reviewer", DependsOn: []string{"coder"}, Prompt: "review code",
				GateOutputs: []managed.GateOutputSpec{{Name: "review_gate", Path: "review.json", GateKind: "review", Required: true}},
			},
		},
	}); err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	rec, err := orch.GetRun(t.Context(), "ws-rw", "run-rw-1")
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if rec.State != managed.StateCompleted || rec.Result.TotalReworks != 1 || rec.Result.ReworkCounts["coder"] != 1 || rec.Result.NodeAttempts["coder"] != 2 {
		t.Fatalf("unexpected rework result: state=%s result=%#v", rec.State, rec.Result)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(coderAttempts) != 2 || coderAttempts[0] != 1 || coderAttempts[1] != 2 || !strings.Contains(coderPrompts[1], "add missing nil check") {
		t.Fatalf("expected coder attempts [1 2] with feedback, got attempts=%v prompts=%q", coderAttempts, coderPrompts)
	}
}

func TestOrchestratorGateKindReworkExceedsBudgetFailsRun(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/sandboxes" {
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-rw-fail", TemplateID: "tmpl"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tmpl",
		ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	orch, _ := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: managed.NewMemoryStore(), Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			if node.ID == "reviewer" {
				return managed.NodeResult{
					NodeID: "reviewer", State: string(managed.StateCompleted),
					Outputs: map[string]string{"review_gate": `{"decision":"rework","rework_target":"coder","reason":"still broken"}`},
				}, nil
			}
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted)}, nil
		},
	})

	_, _ = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-rw", RunID: "run-rw-cap", Domain: managed.DomainTask, ClusterID: "c1",
		Rework: managed.ReworkPolicy{MaxReworksPerTarget: 1, MaxTotalReworks: 2},
		Nodes: []managed.NodeSpec{
			{ID: "coder", Prompt: "code"},
			{ID: "reviewer", DependsOn: []string{"coder"}, GateOutputs: []managed.GateOutputSpec{{Name: "review_gate", Path: "review.json", GateKind: "review"}}},
		},
	})
	_, _ = orch.ProcessOne(t.Context())
	rec, _ := orch.GetRun(t.Context(), "ws-rw", "run-rw-cap")
	if rec.State != managed.StateFailed || !strings.Contains(rec.ErrorMessage, "rework budget exceeded") {
		t.Fatalf("expected budget exceeded failure, got state=%s err=%q", rec.State, rec.ErrorMessage)
	}
}

func TestRunACPNodeReadsGateOutputAndReworkAttemptTranscript(t *testing.T) {
	t.Parallel()

	var attemptCounter atomic.Int32
	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/sandboxes" || r.URL.Path == "/v2/sandboxes"):
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-acp-rw", TemplateID: "tmpl"})
		case r.URL.Path == "/files":
			w.WriteHeader(http.StatusOK)
			if attemptCounter.Load() <= 2 {
				_, _ = w.Write([]byte(`{"decision":"rework","feedback":"fix boundary"}`))
			} else {
				_, _ = w.Write([]byte(`{"decision":"approve","feedback":"verified"}`))
			}
		case r.URL.Path == "/process.Process/Start":
			attemptCounter.Add(1)
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 88}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-rw"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer acpSrv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tmpl",
		ClientConfig: e2bclient.Config{APIURL: acpSrv.URL, SandboxDomain: "e2b.local", DataProxyAddr: strings.TrimPrefix(acpSrv.URL, "http://"), DataScheme: "http"},
	})
	store := managed.NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()
	orch, _ := managed.NewOrchestrator(managed.Config{Pool: pool, Store: store, Blobs: blobs})

	_, _ = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-acp-rw", RunID: "run-acp-rw", Domain: managed.DomainTask, ClusterID: "c1",
		Rework: managed.ReworkPolicy{MaxReworksPerTarget: 2, MaxTotalReworks: 2},
		Nodes: []managed.NodeSpec{
			{ID: "coder", RuntimeID: "pi", Prompt: "code"},
			{ID: "reviewer", DependsOn: []string{"coder"}, RuntimeID: "pi", Prompt: "review", GateOutputs: []managed.GateOutputSpec{{Name: "gate", Path: "review.json", GateKind: "review", Required: true}}},
		},
	})
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	rec, err := orch.GetRun(t.Context(), "ws-acp-rw", "run-acp-rw")
	if err != nil || rec.State != managed.StateCompleted || rec.Result.TotalReworks != 1 || rec.Result.NodeAttempts["coder"] != 2 {
		t.Fatalf("unexpected run state=%#v err=%v", rec, err)
	}
	seg1, _ := store.ListSegments(t.Context(), "ws-acp-rw", "run-acp-rw", "coder", 1)
	seg2, _ := store.ListSegments(t.Context(), "ws-acp-rw", "run-acp-rw", "coder", 2)
	if len(seg1) == 0 || len(seg2) == 0 {
		t.Fatalf("expected transcripts for coder attempts 1 and 2, got len1=%d len2=%d", len(seg1), len(seg2))
	}
}
