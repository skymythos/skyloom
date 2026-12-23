package remotetask

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/recoverytest"
	runtimesnapshottest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/runtimesnapshottest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestE2BExpiredSandboxRestoreAndStageResumeFlow(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	oldAlive := true
	tarArchive := buildTestRuntimeTarGz(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		alive := oldAlive
		mu.Unlock()
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/sandboxes" || r.URL.Path == "/v2/sandboxes"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-new","templateID":"tpl-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes/sbx-old":
			if !alive {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-old","templateID":"tpl-1","state":"running"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes/sbx-new":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sandboxID":"sbx-new","templateID":"tpl-1","state":"running"}`))
		case r.URL.Path == "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeConnectFrame(w, map[string]any{"result": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}})
		case r.Method == http.MethodGet && r.URL.Path == "/files":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(tarArchive)
		case r.Method == http.MethodPost && r.URL.Path == "/files":
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-e2e", DefaultTemplate: "tpl-1",
		ClientConfig: e2bclient.Config{
			APIURL:        srv.URL,
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: strings.TrimPrefix(srv.URL, "http://"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	managedStore := managed.NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()
	orch, err := managed.NewOrchestrator(managed.Config{Pool: pool, Store: managedStore, Blobs: blobs})
	if err != nil {
		t.Fatal(err)
	}

	wsID, taskID := "ws-e2e", "task-e2e"
	_, _, err = managedStore.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: wsID, RunID: taskID, Domain: managed.DomainTask, ClusterID: "e2b-e2e",
		Nodes: []managed.NodeSpec{
			{ID: "step-1", RuntimeID: "codex", Prompt: "inspect entry"},
			{ID: "step-2", RuntimeID: "codex", Prompt: "implement fix", DependsOn: []string{"step-1"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed, _, err := managedStore.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	writeOfflineTestTranscript(t, managedStore, blobs, wsID, taskID, "step-1", 1, claimed.WriterEpoch)
	_ = managedStore.SaveCheckpoint(t.Context(), wsID, taskID, claimed.WriterEpoch, managed.Checkpoint{
		SandboxID: "sbx-old",
		DAGState:  map[string]dagengine.State{"step-1": dagengine.Succeeded, "step-2": dagengine.Failed},
		NodeSessions: map[string]managed.NodeSessionState{
			"step-2": {ACPSessionID: "sess-step2"},
		},
	})
	if err := managedStore.FailRun(t.Context(), wsID, taskID, claimed.WriterEpoch, "step-2 failed", managed.RunResult{
		Nodes: map[string]managed.NodeResult{
			"step-1": {NodeID: "step-1", Attempt: 1, State: string(managed.StateCompleted), ACPSessionID: "s-off"},
			"step-2": {NodeID: "step-2", Attempt: 1, State: string(managed.StateFailed), ACPSessionID: "sess-step2", Error: "step-2 failed"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Capture runtime snapshot before sbx-old expires.
	snapSvc := runtimesnapshot.NewService(
		runtimesnapshottest.NewMemoryStore(),
		runtimesnapshottest.NewMemoryCatalog(),
		runtimesnapshot.Limits{MaxFiles: 4, MaxFileBytes: 1 << 20, MaxTotalBytes: 4 << 20},
	)
	coordinator, err := NewServiceRuntimeSnapshotCoordinator(snapSvc, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldClient, err := managedrunner.NewClient(managedrunner.ClientConfig{
		Pool: pool, Orchestrator: orch, ClusterID: "e2b-e2e", SandboxID: "sbx-old",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = oldClient.Close() }()

	snapRec, err := coordinator.Capture(t.Context(), CaptureRuntimeRequest{
		SnapshotID: "snap-e2e-1", TaskID: taskID, WorkspaceID: wsID, Runner: oldClient,
		RuntimeGeneration: 1, ExecutionGeneration: 1, CreatedAt: time.Now().UTC(),
	})
	if err != nil || snapRec.Status != runtimesnapshot.SnapshotReady {
		t.Fatalf("Capture = %+v err=%v", snapRec, err)
	}

	// Simulate E2B 30m idle timeout reclaiming sbx-old without SandboxDeleted=true.
	mu.Lock()
	oldAlive = false
	mu.Unlock()

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	provider, err := managedrunner.NewProvider(pool, "e2b-e2e")
	if err != nil {
		t.Fatal(err)
	}
	oldHandle := sandbox.Handle{
		ID: "sb-old", TaskID: "sb-old", PublicTaskID: taskID, WorkspaceID: wsID, ProviderID: "e2b",
		Properties:   map[string]string{"e2b_cluster_id": "e2b-e2e", "e2b_sandbox_id": "sbx-old"},
		RunnerAccess: sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: managedrunner.FormatEndpoint("e2b-e2e", "sbx-old"), Generation: 1},
	}
	record := validV1PersistedRecord()
	record.CapabilityLock = sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion}
	record.TaskID = taskID
	record.WorkspaceID = wsID
	record.SandboxID = "sb-old"
	record.Sandbox = oldHandle
	record.Creation = CreationState{RunID: "create-e2e", Status: CreationSucceeded, Step: CreationDone}
	record.RuntimeGeneration = 1
	record.ActiveExecutionGeneration = 1
	record.RetentionExecutionGeneration = 1
	record.SnapshotID = snapRec.ID
	record.SnapshotStatus = string(runtimesnapshot.SnapshotReady)
	record.SnapshotManifestSHA256 = snapRec.ManifestSHA256
	record.Lost = true
	record.SandboxDeleted = false
	record.Request = testOwnedRequest(CreateRequest{
		TaskID: taskID, WorkspaceID: wsID, Title: "e2e restore",
		FlowID: "feature-delivery", FlowVersion: "1.4.2",
		Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main",
		CreatedByUserID: "user-1",
		ModelRef:        llmgateway.ModelRef{GatewayID: "gateway", Model: "coding"},
		Runtime: RuntimeSelection{
			Revision: 1, RunnerImage: "registry.example/runner@sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
			CPURequestMillis: 250, MemoryRequestMiB: 512, CPULimitMillis: 1000, MemoryLimitMiB: 1024, MaxRetentionSeconds: 60,
		},
		Git: GitSelection{BaseRevision: "dddddddddddddddddddddddddddddddddddddddd"},
		ExecutableFlow: &ExecutableFlow{
			WorkNodes: []ExecutableStage{
				{ID: "step-1", Title: "入口摘要", Prompt: "inspect entry"},
				{ID: "step-2", Title: "实现修复", DependsOn: []string{"step-1"}, Prompt: "implement fix"},
			},
		},
	})
	record.Model = ModelSelection{
		GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Profile: "coding",
		ProviderID: "openai", ModelID: "gpt", Protocol: "openai-responses", ContextWindowTokens: 100000, MaxOutputTokens: 16000,
	}
	record.GatewayAuthority = "gateway.example:80"

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	broker := sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now })
	manager := &Manager{
		ctx:              ctx,
		cancel:           cancel,
		now:              func() time.Time { return now },
		provider:         provider,
		runtimeSnapshots: coordinator,
		secretLeases:     broker,
		recoveries:       recoverytest.New(),
		repository:       newMemoryRecordRepository(record),
		records:          map[string]persistedRecord{taskID: record},
		routes:           make(map[string]*route),
		taskOrder:        []string{taskID},
		tokenKey:         []byte("0123456789abcdef0123456789abcdef"),
		installationID:   "fusion-local",
		templateRef:      "tpl-1",
		gitProxyAddress:  "control-plane:8082",
		secretLeaseTTL:   10 * time.Minute,
		readyTimeout:     2 * time.Second,
		authorizeCreation: func(ctx context.Context, _ CreateRequest) (context.Context, error) {
			return ctx, nil
		},
		resolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{GatewayID: "gateway", GatewayRevision: 1, Model: "coding", ProviderID: "openai", ModelID: "gpt", BaseURL: "http://gateway.example/v1", Secret: "sk-test"}, nil
		},
		resolveGit: func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			return gitconnector.ResolvedCredential{Selection: gitconnector.Selection{ConnectorID: "git-1", ConnectorRevision: 1, CredentialRevision: 1, Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}, Secret: "git-secret"}, nil
		},
		resolveRuntime: func(context.Context) (RuntimeSelection, error) {
			return record.Request.Runtime, nil
		},
		refreshCapabilities: func(_ context.Context, _ CreateRequest, _ string, frozen sandbox.CapabilityLock) (CapabilityResolution, error) {
			return CapabilityResolution{Lock: frozen}, nil
		},
		usesInProcessRunner: func(h sandbox.Handle, a sandbox.RunnerAccess) bool {
			return h.ProviderID == "e2b" && a.Mode == sandbox.RunnerAccessDirect
		},
		dialRunnerAccess: func(access sandbox.RunnerAccess, _ string) (runnerport.Client, error) {
			clusterID, sandboxID, _ := managedrunner.ParseEndpoint(access.Endpoint)
			return managedrunner.NewClient(managedrunner.ClientConfig{
				Pool: pool, Orchestrator: orch, ClusterID: clusterID, SandboxID: sandboxID,
			})
		},
	}

	if err := manager.recover(t.Context()); err != nil {
		t.Fatalf("recover: %v", err)
	}

	// ConversationArchive prefers inProcess transcript even though snapshot capture could not build metadata.json archive.
	archive, err := manager.GetConversationArchive(t.Context(), wsID, taskID)
	if err != nil || archive.Status != "ready" || archive.Document == nil || len(archive.Document.Messages) != 2 {
		t.Fatalf("GetConversationArchive = %+v err=%v", archive, err)
	}

	// RestoreRuntime succeeds on expired E2B sandbox without 409 Conflict.
	restoredSnap, err := manager.RestoreRuntime(t.Context(), RestoreTaskRequest{
		WorkspaceID: wsID, TaskID: taskID, SnapshotID: snapRec.ID,
		RequestedByUserID: "user-1", IdempotencyKey: "restore-e2e-1",
	})
	if err != nil {
		t.Fatalf("RestoreRuntime on expired E2B sandbox: %v", err)
	}
	if !restoredSnap.RuntimeAvailable || restoredSnap.RuntimeGeneration != 2 {
		t.Fatalf("unexpected restored snapshot: %#v", restoredSnap)
	}

	// ResumeStage succeeds against the restored E2B runtime.
	if err := manager.ResumeStage(t.Context(), ResumeStageInput{
		WorkspaceID: wsID, TaskID: taskID, WorkNodeID: "step-2",
		CreatedByUserID: "user-1", CommandID: "resume-e2e-1", Text: "retry step-2 cleanly",
	}); err != nil {
		t.Fatalf("ResumeStage after E2B restore: %v", err)
	}
	op, err := manager.RecoveryStatus(t.Context(), wsID, taskID, "resume-e2e-1")
	if err != nil || op.Status != "applied" {
		t.Fatalf("RecoveryStatus = %+v err=%v", op, err)
	}
	postRec, err := managedStore.GetRun(t.Context(), wsID, taskID)
	if err != nil || postRec.EffectiveExecutionGeneration() != 2 || postRec.EffectiveRuntimeGeneration() != 2 || postRec.State != managed.StateQueued {
		t.Fatalf("unexpected post-resume managed record: %+v err=%v", postRec, err)
	}
}

func writeConnectFrame(w io.Writer, msg any) {
	body, _ := json.Marshal(msg)
	var header [5]byte
	binary.BigEndian.PutUint32(header[1:5], uint32(len(body)))
	_, _ = w.Write(header[:])
	_, _ = w.Write(body)
}

func buildTestRuntimeTarGz(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	content, _ := json.Marshal(map[string]string{"hello": "world"})
	if err := tw.WriteHeader(&tar.Header{Name: "state.json", Mode: 0o644, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
