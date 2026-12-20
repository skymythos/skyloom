package managedrunner_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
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

func TestProviderAndClientFullTaskLifecycle(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var deleted, pushedBranch string
	deleteCount := 0
	stopSrv := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "e2b-sbx-42", TemplateID: "fusion-task-e2b"})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/e2b-sbx-42/connect":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "e2b-sbx-42", TemplateID: "fusion-task-e2b"})
		case r.Method == http.MethodGet && (r.URL.Path == "/sandboxes" || r.URL.Path == "/v2/sandboxes"):
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{{
				SandboxID: "e2b-sbx-42",
				State:     e2bclient.StateRunning,
				Metadata:  map[string]string{"fusion.task_id": "task-1", "fusion.sandbox_id": "sb-1", "fusion.workspace_id": "ws-1"},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes/e2b-sbx-42":
			_ = json.NewEncoder(w).Encode(e2bclient.SandboxInfo{SandboxID: "e2b-sbx-42", State: e2bclient.StateRunning})
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/e2b-sbx-42":
			mu.Lock()
			deleted = "e2b-sbx-42"
			deleteCount++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/files" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte("stage file contents"))
		case r.URL.Path == "/process.Process/Start":
			var req e2bclient.StartProcessRequest
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			if n > 5 {
				_ = json.Unmarshal(buf[5:n], &req)
			}
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			out := ""
			if len(req.Process.Args) > 0 {
				switch req.Process.Args[0] {
				case "rev-parse":
					out = "abc1234\n"
				case "status":
					out = "M a.go\n"
				case "diff":
					out = "diff --git a/a.go b/a.go\n"
				case "clone":
					assertGitLabAuthorization(t, req, "owner-token")
				case "push":
					assertGitLabAuthorization(t, req, "rotated-token")
					mu.Lock()
					pushedBranch = req.Process.Args[2]
					mu.Unlock()
				}
			}
			if out != "" {
				writeRunnerFrame(w, map[string]any{"data": map[string]any{"stdout": []byte(out)}})
			}
			writeRunnerFrame(w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()
	defer close(stopSrv)

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "e2b-task-pool",
		Role:            e2bpool.RoleTask,
		DefaultTemplate: "fusion-task-e2b",
		ClientConfig: e2bclient.Config{
			APIURL:        srv.URL,
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: strings.TrimPrefix(srv.URL, "http://"),
			Capabilities:  e2bclient.Capabilities{SupportsPauseResume: false},
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	store := managed.NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:  pool,
		Store: store,
		Blobs: blobs,
		NodeExecutor: func(ctx context.Context, rec managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted), OutputText: "task-done"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	provider, err := managedrunner.NewProvider(pool, "e2b-task-pool", managedrunner.WithPreviewBaseURL("http://cp.internal:8080", 3000))
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	handle, err := provider.Create(t.Context(), sandbox.SandboxSpec{
		InstallationID: "inst-1",
		SandboxID:      "sb-1",
		TaskID:         "task-1",
		WorkspaceID:    "ws-1",
	})
	if err != nil || handle.Endpoint != managedrunner.FormatEndpoint("e2b-task-pool", "e2b-sbx-42") {
		t.Fatalf("Create handle = %#v err=%v", handle, err)
	}
	wantPreview := "http://cp.internal:8080/internal/e2b-preview/e2b-task-pool/sb-1~e2b-sbx-42/3000/"
	if handle.RunnerAccess.WebEndpoint != wantPreview {
		t.Fatalf("WebEndpoint = %q, want %q", handle.RunnerAccess.WebEndpoint, wantPreview)
	}
	restartedProvider, _ := managedrunner.NewProvider(pool, "e2b-task-pool", managedrunner.WithPreviewBaseURL("http://cp.internal:8080", 3000))
	if !restartedProvider.HasTask(t.Context(), "task-1") {
		t.Fatal("expected restarted Provider.HasTask to recover sandbox handle from E2B metadata")
	}
	status, err := provider.Get(t.Context(), handle)
	if err != nil || !status.Ready || status.Phase != sandbox.PhaseRunning || status.RunnerAccess.WebEndpoint != wantPreview {
		t.Fatalf("Get status = %#v err=%v", status, err)
	}
	clusterID, sandboxID, ok := managedrunner.ParseEndpoint(handle.Endpoint)
	if !ok || clusterID != "e2b-task-pool" || sandboxID != "e2b-sbx-42" {
		t.Fatalf("ParseEndpoint failed: %q", handle.Endpoint)
	}

	client, err := managedrunner.NewClient(managedrunner.ClientConfig{
		Pool:         pool,
		Orchestrator: orch,
		ClusterID:    clusterID,
		SandboxID:    sandboxID,
		PublishMR: func(ctx context.Context, wsID, taskID, branch, headSHA string, pub runnerport.PublishConfig) (runnerport.MergeRequest, error) {
			return runnerport.MergeRequest{Provider: pub.Provider, Branch: branch, URL: "https://git.invalid/mr/7", Number: 7}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	if err := client.Health(t.Context()); err != nil {
		t.Fatalf("Health: %v", err)
	}
	manifest, _ := json.Marshal(map[string]any{
		"workspaceId": "ws-1", "taskId": "task-1", "prompt": "fix bug",
		"repository": map[string]any{"url": "https://git.invalid/org/repo.git", "baseBranch": "main", "baseRevision": "aaa"},
	})
	startRes, err := client.StartExecution(t.Context(), runnerport.StartExecutionRequest{
		Spec:    runnerport.FrozenExecutionSpec{ManifestYAML: manifest},
		Publish: runnerport.PublishConfig{Provider: "gitlab", GitToken: "owner-token"},
	})
	if err != nil || startRes.TaskID != "task-1" {
		t.Fatalf("StartExecution = %#v err=%v", startRes, err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	execState, err := client.GetExecution(t.Context(), runnerport.ExecutionScope{WorkspaceID: "ws-1", TaskID: "task-1"})
	if err != nil || execState.Status != runnerport.ExecutionCompleted {
		t.Fatalf("GetExecution = %#v err=%v", execState, err)
	}
	mu.Lock()
	prematureDelete := deleteCount
	mu.Unlock()
	if prematureDelete != 0 {
		t.Fatalf("expected RetainSandboxOnExit to keep Task sandbox until Provider.Delete, got deleteCount=%d", prematureDelete)
	}

	watchCtx, cancelWatch := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelWatch()
	sub, err := client.WatchExecution(watchCtx, runnerport.WatchExecutionRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-1", TaskID: "task-1"}})
	if err != nil {
		t.Fatalf("WatchExecution: %v", err)
	}
	var gotTerminal bool
	for ev := range sub.Events {
		if ev.Type == runnerport.EventTaskCompleted {
			gotTerminal = true
		}
	}
	if !gotTerminal {
		t.Fatal("expected EventTaskCompleted from WatchExecution")
	}

	checkStageAndEventContent(t, client, blobs)
	diffChunk, err := client.ReadTaskDiff(t.Context(), runnerport.ReadTaskDiffRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-1", TaskID: "task-1"}})
	if err != nil || !strings.Contains(string(diffChunk.Content), "diff --git") {
		t.Fatalf("ReadTaskDiff = %#v err=%v", diffChunk, err)
	}
	mr, err := client.PublishMergeRequest(t.Context(), runnerport.PublishMergeRequestRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-1", TaskID: "task-1"},
		Publish:        runnerport.PublishConfig{Provider: "gitlab", GitToken: "rotated-token"},
	})
	if err != nil || mr.Number != 7 || mr.Branch != "fusion/task-task-1" {
		t.Fatalf("PublishMergeRequest = %#v err=%v", mr, err)
	}
	verifyProviderAndClientOps(t, provider, handle, client, orch)
	if err := provider.Delete(t.Context(), handle); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if deleted != "e2b-sbx-42" || deleteCount != 1 || pushedBranch != "HEAD:refs/heads/fusion/task-task-1" {
		t.Fatalf("unexpected delete/push: deleted=%q count=%d branch=%q", deleted, deleteCount, pushedBranch)
	}
}

func assertGitLabAuthorization(t *testing.T, req e2bclient.StartProcessRequest, token string) {
	t.Helper()
	expected := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:"+token))
	if req.Process.Envs["GIT_CONFIG_VALUE_0"] != expected {
		t.Errorf("incorrect GitLab credential for %s", req.Process.Args[0])
	}
}

func verifyProviderAndClientOps(
	t *testing.T,
	provider *managedrunner.Provider,
	handle sandbox.Handle,
	client *managedrunner.Client,
	orch *managed.Orchestrator,
) {
	t.Helper()
	if err := provider.Bind(t.Context(), handle, "task-1", "ws-1"); err != nil {
		t.Fatalf("Bind: %v", err)
	}
	if !provider.HasTask(t.Context(), "task-1") {
		t.Fatal("expected HasTask(task-1) to remain true after Bind")
	}
	handles, err := provider.List(t.Context())
	if err != nil || len(handles) != 1 {
		t.Fatalf("List = %#v err=%v", handles, err)
	}
	access, err := provider.ResolveRunnerAccess(t.Context(), handle)
	if err != nil || access.Endpoint != handle.Endpoint {
		t.Fatalf("ResolveRunnerAccess = %#v err=%v", access, err)
	}
	stageList, err := client.ListStageFiles(t.Context(), runnerport.ListStageFilesRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-1", TaskID: "task-1"}})
	if err != nil || stageList.Scope != "" {
		t.Fatalf("ListStageFiles = %#v err=%v", stageList, err)
	}
	exp, err := client.ExportRuntime(t.Context(), runnerport.ExportRuntimeRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-1", TaskID: "task-1"},
		SnapshotID:     "snap-1",
	})
	if err != nil || exp.SnapshotID != "snap-1" {
		t.Fatalf("ExportRuntime = %#v err=%v", exp, err)
	}
	_ = exp.Body.Close()
	if _, err := client.ImportRuntime(t.Context(), runnerport.ImportRuntimeRequest{SourceManifest: exp.Manifest}); err != nil {
		t.Fatalf("ImportRuntime: %v", err)
	}
	if _, err := client.VerifyRuntimeRestore(t.Context(), runnerport.VerifyRuntimeRestoreRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-1", TaskID: "task-1"}}); err != nil {
		t.Fatalf("VerifyRuntimeRestore: %v", err)
	}
	if _, err := client.ApplyCommand(t.Context(), runnerport.ApplyCommandRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-1", TaskID: "task-1"},
		Command:        runnerport.SendMessageCommand{Message: "ping"},
	}); err != nil {
		t.Fatalf("ApplyCommand SendMessage: %v", err)
	}
	if _, err := client.StartExecution(t.Context(), runnerport.StartExecutionRequest{
		Spec: runnerport.FrozenExecutionSpec{ManifestYAML: []byte(`{"workspaceId":"ws-1","taskId":"task-cancel","prompt":"c"}`)},
	}); err != nil {
		t.Fatalf("StartExecution task-cancel: %v", err)
	}
	if rec, err := client.ApplyCommand(t.Context(), runnerport.ApplyCommandRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-1", TaskID: "task-cancel"},
		Command:        runnerport.CancelCommand{Reason: "user abort"},
	}); err != nil || rec.Status != runnerport.ExecutionCanceled {
		t.Fatalf("ApplyCommand Cancel = %#v err=%v", rec, err)
	}
	_ = orch
}

func checkStageAndEventContent(t *testing.T, client *managedrunner.Client, blobs *transcriptstore.MemoryBlobSink) {
	t.Helper()
	fileChunk, err := client.ReadStageFile(t.Context(), runnerport.ReadStageFileRequest{Path: "README.md"})
	if err != nil || string(fileChunk.Content) != "stage file contents" {
		t.Fatalf("ReadStageFile = %#v err=%v", fileChunk, err)
	}
	if err := blobs.PutSegment(t.Context(), "seg/ref-1", []byte("stored-segment-bytes")); err != nil {
		t.Fatalf("PutSegment: %v", err)
	}
	content, err := client.ReadEventContent(t.Context(), runnerport.ReadEventContentRequest{ContentRef: "seg/ref-1", Offset: 7, Limit: 7})
	if err != nil || string(content.Content) != "segment" || content.Size != 20 {
		t.Fatalf("ReadEventContent = %#v err=%v", content, err)
	}
	idx := transcriptstore.NewMemoryIndexStore()
	w, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key:                     transcriptstore.CorrelationKey{WorkspaceID: "ws-1", RunID: "run-cas", NodeID: "n1", Attempt: 1, WriterEpoch: 1},
		BlobSink:                blobs,
		IndexStore:              idx,
		CASInlineThresholdBytes: 32,
	})
	if err != nil {
		t.Fatalf("NewStreamWriter: %v", err)
	}
	wantPayload := `{"line":"abcdefghijklmnopqrstuvwxyz-0123456789"}`
	if _, err := w.Append(t.Context(), transcriptstore.EventRecord{Kind: "acp.frame", Payload: []byte(wantPayload)}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	segs, _ := idx.ListSegments(t.Context(), "ws-1", "run-cas", "n1", 1)
	var ptr transcriptstore.CASPointerPayload
	_ = transcriptstore.Replay(t.Context(), blobs, segs, 1, 0, func(rec transcriptstore.EventRecord) error {
		return json.Unmarshal(rec.Payload, &ptr)
	})
	casChunk, err := client.ReadEventContent(t.Context(), runnerport.ReadEventContentRequest{ContentRef: ptr.CASRef, Offset: 0, Limit: 128})
	if err != nil || string(casChunk.Content) != wantPayload {
		t.Fatalf("ReadEventContent(CAS) = %#v err=%v", casChunk, err)
	}
}

func writeRunnerFrame(w http.ResponseWriter, event map[string]any) {
	raw, _ := json.Marshal(map[string]any{"event": event})
	frame, _ := e2bclient.EncodeConnectFrame(0x00, raw)
	_, _ = w.Write(frame)
}

func TestWatchExecutionStreamsRemotePeerSSE(t *testing.T) {
	t.Parallel()

	remoteHub := managed.NewLiveHub(16)
	store := managed.NewMemoryStore()
	peerSubscribed := make(chan struct{}, 1)
	innerPeer := managed.NewLivePeerHandler(
		remoteHub,
		"peer-tok",
		managed.WithLivePeerStore(store),
		managed.WithLivePeerOnSubscribed(func(string, string) {
			select {
			case peerSubscribed <- struct{}{}:
			default:
			}
		}),
	)
	peerSrv := httptest.NewServer(innerPeer)
	defer peerSrv.Close()

	localPool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:    "e2b-task-pool",
		ClientConfig: e2bclient.Config{APIURL: peerSrv.URL},
	})
	localOrch, _ := managed.NewOrchestrator(managed.Config{
		Pool:  localPool,
		Store: store,
		Blobs: transcriptstore.NewMemoryBlobSink(),
	})
	_, _ = localOrch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-sse", RunID: "task-sse", Domain: managed.DomainTask, ClusterID: "e2b-task-pool",
		Nodes: []managed.NodeSpec{{ID: "n1"}},
	})
	// Claim the run using a remote worker ID encoding peerSrv.URL.
	claimed, ok, err := store.ClaimNextRun(t.Context(), managed.EncodeWorkerID("remote-pod", peerSrv.URL), time.Minute, time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("ClaimNextRun ok=%v err=%v", ok, err)
	}

	client, err := managedrunner.NewClient(managedrunner.ClientConfig{
		Pool:          localPool,
		Orchestrator:  localOrch,
		ClusterID:     "e2b-task-pool",
		SandboxID:     "sbx-1",
		SelfPeerURL:   "http://self-pod:8080",
		LivePeerToken: "peer-tok",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	watchCtx, cancelWatch := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelWatch()
	sub, err := client.WatchExecution(watchCtx, runnerport.WatchExecutionRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-sse", TaskID: "task-sse"},
	})
	if err != nil {
		t.Fatalf("WatchExecution: %v", err)
	}
	select {
	case <-peerSubscribed:
	case <-watchCtx.Done():
		t.Fatalf("timed out waiting for peer LiveHub subscription: %v", watchCtx.Err())
	}

	remoteHub.Publish(managed.LiveEvent{
		WorkspaceID: "ws-sse", RunID: "task-sse", NodeID: "n1", Seq: 1,
		Kind: "acp.frame", Payload: []byte(`{"line":"from-remote-pod"}`), Timestamp: time.Now(),
	})
	_ = store.CompleteRun(t.Context(), "ws-sse", "task-sse", claimed.WriterEpoch, managed.RunResult{})
	remoteHub.Publish(managed.LiveEvent{
		WorkspaceID: "ws-sse", RunID: "task-sse", Kind: "run.terminal", Timestamp: time.Now(),
	})

	var sawRemoteMsg, sawTerminal bool
	for ev := range sub.Events {
		if ev.Session != nil && ev.Session.Message == "from-remote-pod" {
			sawRemoteMsg = true
		}
		if ev.Type == runnerport.EventTaskCompleted {
			sawTerminal = true
		}
	}
	if !sawRemoteMsg || !sawTerminal {
		t.Fatalf("expected remote message and terminal event via peer SSE, got msg=%v terminal=%v", sawRemoteMsg, sawTerminal)
	}
}
