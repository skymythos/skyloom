package managedworker_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/managedworker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestWorkerLifecycleChildTaskWaitAndWakeup(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-w-1", TemplateID: "tpl-auto"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "e2b-auto",
		Role:            e2bpool.RoleAutomation,
		DefaultTemplate: "tpl-auto",
		ClientConfig:    e2bclient.Config{APIURL: srv.URL},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	store := managed.NewMemoryStore()
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:  pool,
		Store: store,
		Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			if node.WorkDir != "/workspace/run" {
				return managed.NodeResult{}, errors.New("Automation sandbox must use isolated /workspace/run directory")
			}
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted), OutputText: "done-" + node.ID}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	worker, err := managedworker.New(orch, "e2b-auto")
	if err != nil {
		t.Fatalf("managedworker.New: %v", err)
	}

	req := automation.ExecuteRequest{
		RunID:       "automation-0123456789abcdef0123456789abcdef",
		UserMessage: "check repo",
		Revision: automation.Revision{
			Digest: "sha256:aaa",
			Definition: automation.Definition{
				ID:          "def-1",
				Name:        "Nightly Check",
				WorkspaceID: "ws-1",
				Revision:    3,
				RunAs:       "user-1",
				Graph: automation.Graph{
					WorkNodes: []automation.Node{
						{ID: "n1", Name: "Step 1", Task: "inspect", Prompt: "inspect", Model: "gw::m1"},
						{ID: "n2", Name: "Step 2", Prompt: "report", Model: "gw::m1"},
					},
					Edges: []automation.Edge{{Source: "n1", Target: "n2"}},
				},
			},
		},
		Models: []automation.ModelCredential{{
			ModelBinding: automation.ModelBinding{Ref: "gw::m1", GatewayID: "gw", Model: "m1", ModelID: "claude-sonnet", Protocol: agentruntime.ProtocolAnthropicMessages},
			BaseURL:      "https://gw.invalid",
			Secret:       "sk-test",
		}},
		Nodes: []automation.NodeMaterialization{{NodeID: "n1", Values: map[string]string{"FOO": "bar"}}},
	}

	started, err := worker.Start(t.Context(), req)
	if err != nil || started.Status != "queued" || len(started.Nodes) != 2 {
		t.Fatalf("Start = %#v err=%v", started, err)
	}
	if processed, err := orch.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("ProcessOne = %v processed=%v", err, processed)
	}
	got, err := worker.Get(t.Context(), "ws-1", req.RunID)
	if err != nil || got.Status != "succeeded" || got.Nodes[1].Output["text"] != "done-n2" || got.Digest != req.Revision.Digest || got.ExecutionGeneration != 1 {
		t.Fatalf("Get = %#v err=%v", got, err)
	}
	changed := req
	changed.Revision.Digest = "sha256:changed"
	if _, err := worker.Start(t.Context(), changed); !errors.Is(err, managed.ErrInvalidSpec) {
		t.Fatalf("Start with changed digest = %v", err)
	}
	t.Run("reconcile a pre-upgrade result", func(t *testing.T) {
		record, err := store.GetRun(t.Context(), req.WorkspaceID(), req.RunID)
		if err != nil {
			t.Fatal(err)
		}
		spec := record.Spec
		spec.Automation = nil
		spec.RunID = "automation-before-identity"
		if _, err := orch.SubmitRun(t.Context(), spec); err != nil {
			t.Fatal(err)
		}
		if processed, err := orch.ProcessOne(t.Context()); err != nil || !processed {
			t.Fatalf("ProcessOne = %v, %v", processed, err)
		}
		admitted := automation.Run{ID: spec.RunID, WorkspaceID: spec.WorkspaceID, Digest: req.Revision.Digest, Status: "running", ExecutionGeneration: 1, WriterEpoch: 1}
		legacyWorker := worker.WithLegacyRunLookup(func(_ context.Context, workspaceID, runID string) (automation.Run, error) {
			if workspaceID != spec.WorkspaceID || runID != spec.RunID {
				return automation.Run{}, agentsservice.ErrNotFound
			}
			return admitted, nil
		})
		observed, err := legacyWorker.Get(t.Context(), spec.WorkspaceID, spec.RunID)
		if err != nil || observed.Digest != admitted.Digest || observed.Status != "succeeded" || observed.ExecutionGeneration != 1 || observed.Nodes[1].Output["text"] != "done-n2" {
			t.Fatalf("Get legacy run = %#v, %v", observed, err)
		}
		admitted.ExecutionGeneration = 2
		if _, err := legacyWorker.Get(t.Context(), spec.WorkspaceID, spec.RunID); !errors.Is(err, agentsservice.ErrConflict) {
			t.Fatalf("Get legacy run for a newer generation = %v", err)
		}
	})

	// Test InvokeChildTask + OnChildTaskTerminal on a separate parked run.
	waitReq := req
	waitReq.RunID = "automation-fedcba9876543210fedcba9876543210"
	_, _ = worker.Start(t.Context(), waitReq)
	claimed, ok, _ := store.ClaimNextRun(t.Context(), "w1", time.Minute, got.UpdatedAt)
	if !ok {
		t.Fatal("expected ClaimNextRun")
	}
	childID, err := worker.InvokeChildTask(t.Context(), claimed, "n1", 1, "idem-child-1", map[string]dagengine.State{"n1": dagengine.Succeeded}, func(context.Context) (string, error) {
		return "task-sub-1", nil
	})
	if err != nil || childID != "task-sub-1" {
		t.Fatalf("InvokeChildTask = %q err=%v", childID, err)
	}
	if parked, _ := worker.Get(t.Context(), "ws-1", waitReq.RunID); parked.Status != "waiting" {
		t.Fatalf("expected waiting parent, got %#v", parked)
	}
	if err := worker.OnChildTaskTerminal(t.Context(), "task-sub-1", "completed", "all green"); err != nil {
		t.Fatalf("OnChildTaskTerminal: %v", err)
	}
	if woke, _ := worker.Get(t.Context(), "ws-1", waitReq.RunID); woke.Status != "queued" {
		t.Fatalf("expected queued after wakeup, got %#v", woke)
	}

	// Cancel + Recover + NotFound error mapping.
	canceled, err := worker.Cancel(t.Context(), "ws-1", waitReq.RunID)
	if err != nil || canceled.Status != "canceled" || canceled.Digest != waitReq.Revision.Digest || canceled.ExecutionGeneration != 1 {
		t.Fatalf("Cancel = %#v err=%v", canceled, err)
	}
	if _, err := worker.Recover(t.Context(), waitReq); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if _, err := worker.Get(t.Context(), "ws-1", "missing-run"); !errors.Is(err, agentsservice.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	// Standalone task notifications without parent invocation must be a clean no-op.
	if err := worker.OnChildTaskTerminal(t.Context(), "unrelated-task", "failed", "err"); err != nil {
		t.Fatalf("expected nil on unrelated task, got %v", err)
	}
}

func TestWorkerMaterializesPackagesMCPAndLarkCLI(t *testing.T) {
	t.Parallel()

	var seenSpec managed.NodeSpec
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/sandboxes" {
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-mat", TemplateID: "tpl-auto"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "e2b-auto", DefaultTemplate: "tpl-auto", ClientConfig: e2bclient.Config{APIURL: srv.URL}})
	store := managed.NewMemoryStore()
	orch, _ := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			seenSpec = node
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted)}, nil
		},
	})
	worker, _ := managedworker.New(orch, "e2b-auto")
	req := automation.ExecuteRequest{
		RunID: "automation-mat-1",
		Revision: automation.Revision{
			Definition: automation.Definition{
				ID: "def-1", WorkspaceID: "ws-mat", RunAs: "usr-1",
				Repositories: []automation.Repository{{URL: "https://github.com/example/project", BaseBranch: "main"}},
				Graph: automation.Graph{WorkNodes: []automation.Node{{
					ID: "n1", Task: "检查发布结果", Prompt: "检查发布结果", RolePrompt: "你是发布审核员", RuntimeID: "codex", Model: "gw::review",
				}}},
			},
		},
		Targets: []automation.WorkTarget{{RepositoryID: "1", URL: "https://github.com/example/project", Branch: "main", SHA: "aabbccddeeff00112233445566778899aabbccdd"}},
		Models: []automation.ModelCredential{{
			ModelBinding: automation.ModelBinding{Ref: "gw::review", ModelID: "review-model", Protocol: agentruntime.ProtocolOpenAIResponses},
			BaseURL:      "https://gw.invalid",
			Secret:       "test-model-key",
		}},
		Downloads: &automation.CapabilityDownloads{BaseURL: "https://cp.internal/internal/capabilities", Token: "dl-tok-secret"},
		Nodes: []automation.NodeMaterialization{{
			NodeID:       "n1",
			Packages:     []automation.CapabilityPackage{{Kind: "skill", Name: "go-test", Digest: "abcd"}},
			MCPEndpoints: []automation.MCPEndpoint{{Name: "jira", URL: "https://mcp.internal/jira", Headers: []automation.HTTPHeader{{Name: "Authorization", Value: "Bearer mcp-tok"}}}},
			LarkCLI:      []agentbotv1.LarkCLIConnection{{ID: "conn-1", Provider: "lark", Token: "lark-tok-secret"}},
		}},
	}
	if _, err := worker.Start(t.Context(), req); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	if seenSpec.Prompt != "检查发布结果" || seenSpec.RuntimeID != "codex" ||
		seenSpec.Model.ModelID != "review-model" || seenSpec.Model.Instructions != "你是发布审核员" {
		t.Fatalf("unexpected Prompt, Agent runtime or model at executor: prompt=%q runtime=%q model=%q", seenSpec.Prompt, seenSpec.RuntimeID, seenSpec.Model.ModelID)
	}
	if seenSpec.Materialize == nil || len(seenSpec.Materialize.Packages) != 1 || seenSpec.Materialize.Packages[0].DownloadURL != "https://cp.internal/internal/capabilities/abcd" ||
		len(seenSpec.Materialize.MCPServers) != 1 || seenSpec.Materialize.MCPServers[0].Headers["Authorization"] != "Bearer mcp-tok" ||
		len(seenSpec.Materialize.LarkCLI) != 1 || seenSpec.Materialize.LarkCLI[0].ID != "conn-1" {
		t.Fatalf("unexpected materialized NodeSpec: %#v", seenSpec.Materialize)
	}
	saved, _ := store.GetRun(t.Context(), "ws-mat", "automation-mat-1")
	if saved.Spec.Nodes[0].Materialize != nil {
		t.Fatalf("expected persisted RunSpec to strip transient Materialize secrets, got %#v", saved.Spec.Nodes[0].Materialize)
	}
}

func TestWorkerProjectRunUsesNodeAttemptsOnRework(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/sandboxes" {
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "e2b-auto", DefaultTemplate: "tpl-auto", ClientConfig: e2bclient.Config{APIURL: srv.URL}})
	store := managed.NewMemoryStore()
	orch, _ := managed.NewOrchestrator(managed.Config{Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink()})
	worker, _ := managedworker.New(orch, "e2b-auto")

	req := automation.ExecuteRequest{
		RunID: "automation-attempt-1",
		Revision: automation.Revision{
			Definition: automation.Definition{
				ID: "def-1", WorkspaceID: "ws-att", RunAs: "usr-1",
				Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "n1", Prompt: "run"}}},
			},
		},
	}
	started, err := worker.Start(t.Context(), req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	claimed, ok, _ := store.ClaimNextRun(t.Context(), "w1", time.Minute, started.CreatedAt)
	if !ok {
		t.Fatal("ClaimNextRun expected ok")
	}
	if err := store.CompleteRun(t.Context(), "ws-att", "automation-attempt-1", claimed.WriterEpoch, managed.RunResult{
		NodeAttempts: map[string]int{"n1": 3},
		Nodes:        map[string]managed.NodeResult{"n1": {NodeID: "n1", Attempt: 1, State: string(managed.StateCompleted)}},
	}); err != nil {
		t.Fatalf("CompleteRun: %v", err)
	}
	got, err := worker.Get(t.Context(), "ws-att", "automation-attempt-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got.Nodes) != 1 || got.Nodes[0].Attempt != 3 {
		t.Fatalf("expected projected Attempt=3 from NodeAttempts, got %#v", got.Nodes)
	}
}

func TestWorkerDynamicClusterResolverFailClosedAndRecoverPreservation(t *testing.T) {
	t.Parallel()

	var usedClusterB bool
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/sandboxes" {
			usedClusterB = true
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-b-1", TemplateID: "tpl-b"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srvB.Close()

	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/sandboxes" {
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-a-1", TemplateID: "tpl-a"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srvA.Close()

	pool, err := e2bpool.NewPool(
		e2bpool.ClusterConfig{ClusterID: "e2b-a", Role: e2bpool.RoleAutomation, DefaultTemplate: "tpl-a", ClientConfig: e2bclient.Config{APIURL: srvA.URL}},
		e2bpool.ClusterConfig{ClusterID: "e2b-b", Role: e2bpool.RoleGeneral, DefaultTemplate: "tpl-b", ClientConfig: e2bclient.Config{APIURL: srvB.URL}},
	)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	store := managed.NewMemoryStore()
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted)}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	resolvedID := "e2b-b"
	var resolverErr error
	worker, err := managedworker.New(orch, "e2b-a", managedworker.WithClusterResolver(func(_ context.Context, wsID string) (string, error) {
		if wsID == "" {
			return "", errors.New("missing workspace")
		}
		return resolvedID, resolverErr
	}))
	if err != nil {
		t.Fatalf("managedworker.New: %v", err)
	}

	req := automation.ExecuteRequest{
		RunID: "automation-dyn-1",
		Revision: automation.Revision{
			Definition: automation.Definition{
				ID: "def-dyn", WorkspaceID: "ws-dyn", RunAs: "usr-1",
				Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "n1", Prompt: "run"}}},
			},
		},
	}
	if _, err := worker.Start(t.Context(), req); err != nil {
		t.Fatalf("Start on dynamic cluster: %v", err)
	}
	rec, err := store.GetRun(t.Context(), "ws-dyn", "automation-dyn-1")
	if err != nil || rec.Spec.ClusterID != "e2b-b" {
		t.Fatalf("persisted ClusterID = %q err=%v, want e2b-b", rec.Spec.ClusterID, err)
	}
	if processed, err := orch.ProcessOne(t.Context()); err != nil || !processed || !usedClusterB {
		t.Fatalf("ProcessOne processed=%v usedClusterB=%v err=%v", processed, usedClusterB, err)
	}

	// Resolver failure must fail closed for a new run rather than falling back to e2b-a.
	resolverErr = errors.New("cluster disabled")
	failReq := req
	failReq.RunID = "automation-dyn-fail"
	if _, err := worker.Start(t.Context(), failReq); err == nil {
		t.Fatal("expected Start to fail closed when resolver returns error")
	}
	if _, getErr := store.GetRun(t.Context(), "ws-dyn", failReq.RunID); !errors.Is(getErr, managed.ErrRunNotFound) {
		t.Fatalf("failed Start must not persist run, got err=%v", getErr)
	}

	// Recover for existing run preserves persisted ClusterID even when resolver fails or switches.
	resolvedID = "e2b-a"
	if _, err := worker.Recover(t.Context(), req); err != nil {
		t.Fatalf("Recover existing run despite resolver failure: %v", err)
	}
	recAfter, _ := store.GetRun(t.Context(), "ws-dyn", "automation-dyn-1")
	if recAfter.Spec.ClusterID != "e2b-b" {
		t.Fatalf("Recover changed persisted ClusterID to %q, want e2b-b", recAfter.Spec.ClusterID)
	}
	// Recover for missing run uses resolver and fails closed if resolver fails.
	if _, err := worker.Recover(t.Context(), failReq); err == nil {
		t.Fatal("expected Recover of unknown run to fail closed when resolver fails")
	}
}

func TestWorkerProjectRunPopulatesTelemetryAndResultOutput(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/sandboxes" {
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "e2b-auto", DefaultTemplate: "tpl-auto", ClientConfig: e2bclient.Config{APIURL: srv.URL}})
	store := managed.NewMemoryStore()
	orch, _ := managed.NewOrchestrator(managed.Config{Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink()})
	worker, _ := managedworker.New(orch, "e2b-auto")

	req := automation.ExecuteRequest{
		RunID: "automation-telemetry-1",
		Revision: automation.Revision{
			Definition: automation.Definition{
				ID: "def-tel", WorkspaceID: "ws-tel", RunAs: "usr-1",
				Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "s1", Prompt: "run"}}},
			},
		},
	}
	started, err := worker.Start(t.Context(), req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	claimed, ok, _ := store.ClaimNextRun(t.Context(), "w1", time.Minute, started.CreatedAt)
	if !ok {
		t.Fatal("ClaimNextRun expected ok")
	}
	nodeStart := started.CreatedAt.Add(1 * time.Second)
	nodeEnd := nodeStart.Add(2500 * time.Millisecond)
	if err := store.CompleteRun(t.Context(), "ws-tel", "automation-telemetry-1", claimed.WriterEpoch, managed.RunResult{
		Nodes: map[string]managed.NodeResult{
			"s1": {
				NodeID: "s1", Attempt: 1, State: string(managed.StateCompleted),
				OutputText: "MARKER-OK",
				StartedAt:  nodeStart,
				FinishedAt: nodeEnd,
				Usage:      managed.ModelUsage{InputTokens: 110, OutputTokens: 35},
			},
		},
	}); err != nil {
		t.Fatalf("CompleteRun: %v", err)
	}
	got, err := worker.Get(t.Context(), "ws-tel", "automation-telemetry-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ActiveMillis != 2500 {
		t.Fatalf("expected ActiveMillis=2500, got %d", got.ActiveMillis)
	}
	if got.Usage == nil || got.Usage.InputTokens != 110 || got.Usage.OutputTokens != 35 {
		t.Fatalf("expected root Usage {110, 35}, got %#v", got.Usage)
	}
	if len(got.Nodes) != 1 || got.Nodes[0].Usage == nil || got.Nodes[0].Usage.InputTokens != 110 {
		t.Fatalf("expected node Usage, got %#v", got.Nodes)
	}
	if !got.Nodes[0].StartedAt.Equal(nodeStart) || !got.Nodes[0].FinishedAt.Equal(nodeEnd) {
		t.Fatalf("expected node timestamps %v..%v, got %v..%v", nodeStart, nodeEnd, got.Nodes[0].StartedAt, got.Nodes[0].FinishedAt)
	}
	if got.Nodes[0].Output[automation.ResultField] != "MARKER-OK" || got.Nodes[0].Output["text"] != "MARKER-OK" {
		t.Fatalf("expected both result and text output fields, got %#v", got.Nodes[0].Output)
	}
}

func TestWorkerReportsPlatformInfoAndRespectsClusterResolver(t *testing.T) {
	t.Parallel()
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:  mustTestPool(t, "http://127.0.0.1:0"),
		Store: managed.NewMemoryStore(),
		Blobs: transcriptstore.NewMemoryBlobSink(),
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	w, err := managedworker.New(orch, "cluster-default")
	if err != nil {
		t.Fatalf("managedworker.New: %v", err)
	}
	info, err := w.Info(t.Context(), "ws-1")
	if err != nil || info.Platform != "linux/"+runtime.GOARCH {
		t.Fatalf("Info = %#v err=%v", info, err)
	}
	custom, err := managedworker.New(orch, "cluster-default",
		managedworker.WithPlatform("linux/amd64"),
		managedworker.WithClusterResolver(func(_ context.Context, ws string) (string, error) {
			if ws == "ws-missing" {
				return "", agentsservice.ErrUnavailable
			}
			return "cluster-custom", nil
		}),
	)
	if err != nil {
		t.Fatalf("managedworker.New custom: %v", err)
	}
	if got, err := custom.Info(t.Context(), "ws-ok"); err != nil || got.Platform != "linux/amd64" {
		t.Fatalf("custom Info = %#v err=%v", got, err)
	}
	if _, err := custom.Info(t.Context(), "ws-missing"); !errors.Is(err, agentsservice.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for failing cluster resolver, got %v", err)
	}
}

func TestWorkerForwardsGitCredentialsToNodeMaterialization(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-git-1", TemplateID: "tpl-auto"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool := mustTestPool(t, srv.URL)
	var captured managed.NodeSpec
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:  pool,
		Store: managed.NewMemoryStore(),
		Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			captured = node
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted)}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	worker, err := managedworker.New(orch, "e2b-test")
	if err != nil {
		t.Fatalf("managedworker.New: %v", err)
	}

	req := automation.ExecuteRequest{
		RunID: "automation-git-cred-1",
		Revision: automation.Revision{
			Digest: "sha256:git",
			Definition: automation.Definition{
				ID: "def-git", Name: "Git Check", WorkspaceID: "ws-1", Revision: 1, RunAs: "u1",
				Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "n1", Name: "Step", Prompt: "check", Model: "gw::m1"}}},
			},
		},
		Models: []automation.ModelCredential{{
			ModelBinding: automation.ModelBinding{Ref: "gw::m1", GatewayID: "gw", Model: "m1", ModelID: "claude-sonnet", Protocol: agentruntime.ProtocolAnthropicMessages},
			BaseURL:      "https://gw.invalid", Secret: "sk-test",
		}},
		Nodes: []automation.NodeMaterialization{{
			NodeID: "n1",
			GitCredentials: []agentbotv1.GitCredential{{
				ScopeURL: "https://gitlab.corp.internal", APIBaseURL: "https://api.gitlab.corp.internal/api/v4",
				Username: "oauth2", Token: "glpat_worker_secret", Identity: "gl-1", Provider: "gitlab",
			}},
		}},
	}
	if _, err := worker.Start(t.Context(), req); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if processed, err := orch.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	if captured.Materialize == nil || len(captured.Materialize.GitCredentials) != 1 || captured.Materialize.GitCredentials[0].Token != "glpat_worker_secret" {
		t.Fatalf("expected GitCredentials forwarded to NodeMaterializationSpec, got %#v", captured.Materialize)
	}
}

func mustTestPool(t *testing.T, url string) *e2bpool.Pool {
	t.Helper()
	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-test", Role: e2bpool.RoleAutomation, DefaultTemplate: "tpl", ClientConfig: e2bclient.Config{APIURL: url},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	return pool
}
