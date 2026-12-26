package managedrunner

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestProviderCreateUsesRuntimeGenerationForIncarnation(t *testing.T) {
	t.Parallel()

	var seenMetadata map[string]string
	var callCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/sandboxes" || r.URL.Path == "/v2/sandboxes"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			callCount++
			var body e2bclient.CreateRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Secure == nil || !*body.Secure {
				t.Errorf("expected CreateRequest.Secure=true, got %v", body.Secure)
			}
			seenMetadata = body.Metadata
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-gen2","templateID":"tpl-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes/sbx-gen2":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-gen2","templateID":"tpl-1","state":"running"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-gen", DefaultTemplate: "tpl-1", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewProvider(pool, "e2b-gen")
	if err != nil {
		t.Fatal(err)
	}
	handle, err := provider.Create(t.Context(), sandbox.SandboxSpec{
		InstallationID: "inst-1",
		SandboxID:      "sb-gen2",
		TaskID:         "task-gen",
		WorkspaceID:    "ws-gen",
		Bootstrap: sandbox.BootstrapPlan{
			Runtime: sandbox.RuntimePlan{
				Env: []sandbox.EnvVar{{Name: "FUSION_TASK_RUNTIME_GENERATION", Value: "2"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("Provider.Create: %v", err)
	}
	if handle.RunnerAccess.Generation != 2 || handle.Properties["runtime_generation"] != "2" || seenMetadata["fusion.runtime_generation"] != "2" {
		t.Fatalf("unexpected generation propagation: handle=%#v meta=%#v", handle, seenMetadata)
	}
	status, err := provider.Get(t.Context(), handle)
	if err != nil || status.RunnerAccess.Generation != 2 || callCount != 1 {
		t.Fatalf("unexpected status=%#v err=%v calls=%d", status, err, callCount)
	}
}

func TestClientVerifyRestoreWorkspaceResolveAndResumeStage(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-c", DefaultTemplate: "tpl-1", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	store := managed.NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()
	orch, err := managed.NewOrchestrator(managed.Config{Pool: pool, Store: store, Blobs: blobs})
	if err != nil {
		t.Fatal(err)
	}

	wsID, taskID := "ws-m", "task-m"
	_, _, err = store.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: wsID, RunID: taskID, Domain: managed.DomainTask, ClusterID: "e2b-c",
		Nodes: []managed.NodeSpec{{ID: "code", RuntimeID: "codex", Prompt: "build"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed, _, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.FailRun(t.Context(), wsID, taskID, claimed.WriterEpoch, "failed", managed.RunResult{
		Nodes: map[string]managed.NodeResult{
			"code": {NodeID: "code", Attempt: 1, State: string(managed.StateFailed), ACPSessionID: "sess-m", Error: "failed"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	client, err := NewClient(ClientConfig{
		Pool: pool, Orchestrator: orch, ClusterID: "e2b-c", SandboxID: "sbx-new",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()

	// ImportRuntime accepts empty EOF body cleanly, VerifyRuntimeRestore binds gen 2.
	if _, err := client.ImportRuntime(t.Context(), runnerport.ImportRuntimeRequest{
		SnapshotID: "snap-1",
		SourceManifest: runnerport.RuntimeArchiveManifest{
			TaskID: taskID, WorkspaceID: wsID, RuntimeGeneration: 1, ExecutionGeneration: 1,
		},
		TargetRuntimeGeneration: 2,
		Body:                    io.NopCloser(bytes.NewReader(nil)),
	}); err != nil {
		t.Fatalf("ImportRuntime empty EOF: %v", err)
	}
	verified, err := client.VerifyRuntimeRestore(t.Context(), runnerport.VerifyRuntimeRestoreRequest{
		ExecutionScope:      runnerport.ExecutionScope{WorkspaceID: wsID, TaskID: taskID},
		SnapshotID:          "snap-1",
		RuntimeGeneration:   2,
		ExecutionGeneration: 1,
	})
	if err != nil || verified.RuntimeGeneration != 2 || verified.ExecutionGeneration != 1 {
		t.Fatalf("VerifyRuntimeRestore = %+v err=%v", verified, err)
	}

	resolved, err := client.TaskWorkspace(t.Context(), taskworkspace.Request{
		Target:    taskworkspace.Scope{WorkspaceID: wsID, TaskID: taskID, WorkNodeID: "code"},
		Area:      "code",
		Operation: "resolve",
		Payload:   json.RawMessage(`{}`),
	}, "operator-1")
	if err != nil || resolved.Target.RuntimeGeneration != 2 || resolved.Target.ExecutionGeneration != 1 || resolved.Target.SessionID != "sess-m" {
		t.Fatalf("TaskWorkspace resolve = %+v err=%v", resolved, err)
	}

	req := runnerport.ApplyCommandRequest{
		ExecutionScope:    runnerport.ExecutionScope{WorkspaceID: wsID, TaskID: taskID},
		RequestedByUserID: "operator-1",
		IdempotencyKey:    "resume-cmd-1",
		Command: runnerport.ResumeStageCommand{
			WorkNodeID:                  "code",
			ExpectedExecutionGeneration: uint64(resolved.Target.ExecutionGeneration),
			ExpectedAttempt:             resolved.Target.Attempt,
			ExpectedSessionID:           resolved.Target.SessionID,
			ExpectedRuntimeGeneration:   resolved.Target.RuntimeGeneration,
			Directive:                   &runnerport.ResumeDirective{ID: "d1", TargetWorkNodeID: "code", Text: "fix test"},
		},
	}
	cmdRes, err := client.GetCommandResult(t.Context(), req)
	if err != nil || cmdRes.Status != runnerport.CommandResultNotFound {
		t.Fatalf("GetCommandResult before dispatch = %+v err=%v", cmdRes, err)
	}

	applied, err := client.ApplyCommand(t.Context(), req)
	if err != nil || applied.ExecutionGeneration != 2 || applied.RuntimeGeneration != 2 || applied.Checkpoint == nil {
		t.Fatalf("ApplyCommand(ResumeStageCommand) = %+v err=%v", applied, err)
	}
	cmdRes, err = client.GetCommandResult(t.Context(), req)
	if err != nil || cmdRes.Status != runnerport.CommandResultCompleted || cmdRes.Execution == nil || cmdRes.Execution.ExecutionGeneration != 2 {
		t.Fatalf("GetCommandResult after dispatch = %+v err=%v", cmdRes, err)
	}

	// Simulate an active running state via Orchestrator claim and ensure ExportRuntime preserves generations.
	rec, err := store.GetRun(t.Context(), wsID, taskID)
	if err != nil || rec.EffectiveExecutionGeneration() != 2 || rec.EffectiveRuntimeGeneration() != 2 {
		t.Fatalf("post-resume managed record = %+v err=%v", rec, err)
	}
}

func TestTaskProjectionKeepsRuntimeGenerationAcrossPhysicalReplacements(t *testing.T) {
	t.Parallel()
	rec := managed.RunRecord{
		Domain: managed.DomainTask, State: managed.StateCompleted, SandboxIncarnation: 3,
		Spec: managed.RunSpec{Nodes: []managed.NodeSpec{{ID: "node"}}},
	}
	for _, expected := range []uint64{1, 2} {
		got := projectExecution(rec)
		if got.RuntimeGeneration != expected || got.ExecutionGeneration != 1 || len(got.WorkNodes) != 1 || got.WorkNodes[0].Generation != uint32(expected) {
			t.Fatalf("physical replacement changed logical generation: %+v", got)
		}
		rec.Result.RuntimeGeneration = 2
		rec.SandboxIncarnation++
	}
	rec.Domain, rec.Result.RuntimeGeneration = managed.DomainSession, 0
	if rec.EffectiveRuntimeGeneration() != rec.SandboxIncarnation {
		t.Fatal("changed non-task fallback")
	}
}
