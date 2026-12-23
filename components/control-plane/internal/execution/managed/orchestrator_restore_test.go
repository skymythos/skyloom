package managed

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestStoreAndOrchestratorRestoreBindAndResumeStage(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes/sbx-restored":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-restored","templateID":"tpl-1","state":"running"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-r", DefaultTemplate: "tpl-1", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	store := NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()
	seenPrompts := make(map[string]string)
	orch, err := NewOrchestrator(Config{
		Pool:  pool,
		Store: store,
		Blobs: blobs,
		NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			seenPrompts[node.ID] = node.Prompt
			return NodeResult{NodeID: node.ID, Attempt: 2, State: string(StateCompleted), ACPSessionID: "sess-2", OutputText: "resumed ok"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	wsID, runID := "ws-r", "run-r"
	_, _, err = store.CreateOrGetRun(t.Context(), RunSpec{
		WorkspaceID: wsID, RunID: runID, Domain: DomainTask, ClusterID: "e2b-r",
		Nodes: []NodeSpec{
			{ID: "step-1", RuntimeID: "codex", Prompt: "initial plan"},
			{ID: "step-2", RuntimeID: "codex", Prompt: "implement fix", DependsOn: []string{"step-1"}},
			{ID: "step-3", RuntimeID: "codex", Prompt: "deliver summary", DependsOn: []string{"step-2"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed, _, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	_ = store.SaveCheckpoint(t.Context(), wsID, runID, claimed.WriterEpoch, Checkpoint{
		DAGState: map[string]dagengine.State{"step-1": dagengine.Succeeded, "step-2": dagengine.Failed},
		NodeSessions: map[string]NodeSessionState{
			"step-1": {ACPSessionID: "sess-1"},
			"step-2": {ACPSessionID: "sess-fail"},
		},
	})
	if err := store.FailRun(t.Context(), wsID, runID, claimed.WriterEpoch, "step-2 failed", RunResult{
		Nodes: map[string]NodeResult{
			"step-1": {NodeID: "step-1", Attempt: 1, State: string(StateCompleted), ACPSessionID: "sess-1", OutputText: "plan done"},
			"step-2": {NodeID: "step-2", Attempt: 1, State: string(StateFailed), ACPSessionID: "sess-fail", Error: "boom"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	bound, err := orch.BindRestoredSandbox(t.Context(), wsID, runID, "sbx-restored", 2, 1)
	if err != nil {
		t.Fatalf("BindRestoredSandbox: %v", err)
	}
	if bound.SandboxID != "sbx-restored" || bound.EffectiveRuntimeGeneration() != 2 || bound.SandboxIncarnation < 2 {
		t.Fatalf("unexpected bound record: %+v", bound)
	}

	// Fence mismatch must fail cleanly.
	_, _, err = orch.ResumeStage(t.Context(), ResumeStageParams{
		WorkspaceID: wsID, RunID: runID, CommandID: "cmd-bad", SandboxID: "sbx-restored",
		WorkNodeID: "step-2", ExpectedExecutionGeneration: 99, ExpectedRuntimeGeneration: 2,
	})
	if !errors.Is(err, ErrStageFenceMismatch) {
		t.Fatalf("expected ErrStageFenceMismatch, got %v", err)
	}

	resumed, receipt, err := orch.ResumeStage(t.Context(), ResumeStageParams{
		WorkspaceID: wsID, RunID: runID, CommandID: "cmd-ok", SandboxID: "sbx-restored",
		WorkNodeID: "step-2", Directive: "add regression check",
		ExpectedExecutionGeneration: 1, ExpectedRuntimeGeneration: 2,
		ExpectedAttempt: 1, ExpectedSessionID: "sess-fail",
	})
	if err != nil {
		t.Fatalf("ResumeStage: %v", err)
	}
	if receipt.ExecutionGeneration != 2 || receipt.RuntimeGeneration != 2 || len(receipt.CheckpointSHA256) != 64 {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}
	if resumed.State != StateQueued || resumed.DAGCheckpoint["step-1"] != dagengine.Succeeded ||
		resumed.DAGCheckpoint["step-2"] != dagengine.Pending || resumed.Result.NodeAttempts["step-2"] != 2 {
		t.Fatalf("unexpected resumed state: %+v", resumed)
	}

	// Idempotent replay with same CommandID returns the original receipt.
	again, againReceipt, err := orch.ResumeStage(t.Context(), ResumeStageParams{
		WorkspaceID: wsID, RunID: runID, CommandID: "cmd-ok", SandboxID: "sbx-restored",
		WorkNodeID: "step-2", ExpectedExecutionGeneration: 1, ExpectedRuntimeGeneration: 2,
	})
	if err != nil || againReceipt != receipt || again.RunID != runID {
		t.Fatalf("idempotent ResumeStage failed: rec=%+v receipt=%+v err=%v", again, againReceipt, err)
	}

	processed, err := orch.ProcessOne(t.Context())
	if err != nil || !processed {
		t.Fatalf("ProcessOne after resume processed=%v err=%v", processed, err)
	}
	if !strings.Contains(seenPrompts["step-2"], "Resume directive:\nadd regression check") {
		t.Fatalf("expected resume directive in step-2 prompt, got %q", seenPrompts["step-2"])
	}
	if !strings.Contains(seenPrompts["step-3"], "resumed ok") {
		t.Fatalf("expected downstream step-3 to re-run with step-2 output, got %q", seenPrompts["step-3"])
	}
	finalRec, err := orch.GetRun(t.Context(), wsID, runID)
	if err != nil {
		t.Fatal(err)
	}
	if finalRec.State != StateCompleted || finalRec.EffectiveExecutionGeneration() != 2 ||
		finalRec.EffectiveRuntimeGeneration() != 2 || finalRec.Result.ResumeReceipts["cmd-ok"].CommandID != "cmd-ok" {
		t.Fatalf("metadata lost after resumed completion: %+v", finalRec)
	}
}
