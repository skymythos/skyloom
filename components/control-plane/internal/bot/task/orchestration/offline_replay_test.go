package remotetask

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	acp "github.com/coder/acp-go-sdk"
)

func TestOfflineReplayRecoveryArchiveAndContentAfterSandboxGone(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-offline", ClientConfig: e2bclient.Config{APIURL: srv.URL},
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

	wsID, taskID := "ws-off", "task-off"
	_, _, err = managedStore.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: wsID, RunID: taskID, Domain: managed.DomainTask, ClusterID: "e2b-offline",
		Nodes: []managed.NodeSpec{
			{ID: "step-1", RuntimeID: "codex", Prompt: "inspect entry"},
			{ID: "step-2", RuntimeID: "codex", Prompt: "parallel check", DependsOn: []string{"step-1"}},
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
	if err := blobs.PutSegment(t.Context(), "seg/off-1", []byte("offline-segment-content")); err != nil {
		t.Fatal(err)
	}
	_ = managedStore.SaveCheckpoint(t.Context(), wsID, taskID, claimed.WriterEpoch, managed.Checkpoint{
		DAGState: map[string]dagengine.State{"step-1": dagengine.Failed},
	})
	if err := managedStore.FailRun(t.Context(), wsID, taskID, claimed.WriterEpoch, "step-1 failed", managed.RunResult{
		Nodes: map[string]managed.NodeResult{
			"step-1": {NodeID: "step-1", Attempt: 1, State: string(managed.StateFailed), ACPSessionID: "s-off", Error: "step-1 failed"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	handle := sandbox.Handle{
		ID: "sb-off", TaskID: "sb-off", PublicTaskID: taskID, WorkspaceID: wsID, ProviderID: "e2b",
		RunnerAccess: sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: managedrunner.FormatEndpoint("e2b-offline", "sbx-gone"), Generation: 1},
	}
	record := validV1PersistedRecord()
	record.TaskID = taskID
	record.WorkspaceID = wsID
	record.SandboxID = "sb-off"
	record.Sandbox = handle
	record.Creation = CreationState{RunID: "create-1", Status: CreationSucceeded, Step: CreationDone}
	record.Request.TaskID = taskID
	record.Request.WorkspaceID = wsID
	record.Request.ExecutableFlow = &ExecutableFlow{
		WorkNodes: []ExecutableStage{
			{ID: "step-1", Title: "入口摘要", Prompt: "inspect entry"},
			{ID: "step-2", Title: "并行分析", DependsOn: []string{"step-1"}, Prompt: "parallel check"},
		},
	}

	manager := &Manager{
		ctx:        t.Context(),
		now:        func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) },
		provider:   &fakeProvider{}, // empty: remote sandbox no longer exists
		repository: newMemoryRecordRepository(record),
		records:    map[string]persistedRecord{taskID: record},
		routes:     make(map[string]*route),
		taskOrder:  []string{taskID},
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

	snap, err := manager.Snapshot(t.Context(), wsID, taskID)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Status != TaskFailed || snap.RuntimeAvailable || len(snap.WorkNodes) != 2 ||
		snap.WorkNodes[0].Status != StageFailed || snap.WorkNodes[1].Status != StagePending {
		t.Fatalf("unexpected recovered snapshot = %#v", snap)
	}

	// Subscribe replays historical session events and ends with RuntimeAvailable=false terminal event.
	sub, err := manager.Subscribe(t.Context(), wsID, taskID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	var events []TaskEvent
	events = append(events, sub.Backlog...)
	for ev := range sub.Events {
		events = append(events, ev)
	}
	if len(events) < 5 {
		t.Fatalf("expected replayed session + terminal events, got %d: %#v", len(events), events)
	}
	var sawUser, sawAssistant, sawTerminal bool
	for _, ev := range events {
		if ev.Type == "session.user_message" && ev.Message == "inspect entry" {
			sawUser = true
		}
		if ev.Type == "session.assistant_message" && ev.Message == "offline reply" {
			sawAssistant = true
		}
		if ev.Type == "task.failed" && ev.Snapshot != nil && !ev.Snapshot.RuntimeAvailable {
			sawTerminal = true
		}
	}
	if !sawUser || !sawAssistant || !sawTerminal {
		t.Fatalf("missing expected replayed events user=%v assistant=%v terminal=%v", sawUser, sawAssistant, sawTerminal)
	}

	// ReadEventContent works offline without route.runner.
	chunk, err := manager.ReadEventContent(t.Context(), wsID, taskID, "seg/off-1", 8, 7)
	if err != nil || chunk.Data != "segment" {
		t.Fatalf("ReadEventContent offline = %#v err=%v", chunk, err)
	}

	// ConversationArchive works offline without runtimeSnapshots and enforces workspace isolation.
	archive, err := manager.GetConversationArchive(t.Context(), wsID, taskID)
	if err != nil || archive.Status != "ready" || archive.Document == nil || len(archive.Document.Messages) != 2 {
		t.Fatalf("GetConversationArchive = %#v err=%v", archive, err)
	}
	if archive.Document.Messages[0].Role != "user" || archive.Document.Messages[1].Text != "offline reply" {
		t.Fatalf("unexpected archive messages = %#v", archive.Document.Messages)
	}
	if _, err := manager.GetConversationArchive(t.Context(), "other-ws", taskID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("cross-workspace archive err = %v", err)
	}

	// Write path remains strictly read-only when sandbox is gone.
	if err := manager.QueueMessage(t.Context(), wsID, taskID, "step-1", "hi"); !errors.Is(err, taskcontract.ErrSessionContinuationUnavailable) {
		t.Fatalf("QueueMessage offline err = %v", err)
	}
}

func TestOfflineCompletedTaskPreservesCompletedStatusWhenSandboxGone(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-done", ClientConfig: e2bclient.Config{APIURL: srv.URL},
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

	wsID, taskID := "ws-done", "task-done"
	_, _, _ = managedStore.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: wsID, RunID: taskID, Domain: managed.DomainTask, ClusterID: "e2b-done",
		Nodes: []managed.NodeSpec{{ID: "step-1", RuntimeID: "codex", Prompt: "ship it"}},
	})
	claimed, _, _ := managedStore.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	writeOfflineTestTranscript(t, managedStore, blobs, wsID, taskID, "step-1", 1, claimed.WriterEpoch)
	if err := managedStore.CompleteRun(t.Context(), wsID, taskID, claimed.WriterEpoch, managed.RunResult{
		Nodes: map[string]managed.NodeResult{
			"step-1": {NodeID: "step-1", Attempt: 1, State: string(managed.StateCompleted), ACPSessionID: "s-done"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	handle := sandbox.Handle{
		ID: "sb-done", TaskID: "sb-done", PublicTaskID: taskID, WorkspaceID: wsID, ProviderID: "e2b",
		RunnerAccess: sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: managedrunner.FormatEndpoint("e2b-done", "sbx-expired"), Generation: 1},
	}
	record := validV1PersistedRecord()
	record.TaskID = taskID
	record.WorkspaceID = wsID
	record.SandboxID = "sb-done"
	record.Sandbox = handle
	record.Creation = CreationState{RunID: "create-done", Status: CreationSucceeded, Step: CreationDone}
	record.Request.TaskID = taskID
	record.Request.WorkspaceID = wsID
	record.Request.ExecutableFlow = &ExecutableFlow{
		WorkNodes: []ExecutableStage{{ID: "step-1", Title: "完成节点", Prompt: "ship it"}},
	}

	manager := &Manager{
		ctx:        t.Context(),
		now:        func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) },
		provider:   &fakeProvider{},
		repository: newMemoryRecordRepository(record),
		records:    map[string]persistedRecord{taskID: record},
		routes:     make(map[string]*route),
		taskOrder:  []string{taskID},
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
	snap, err := manager.Snapshot(t.Context(), wsID, taskID)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Status != TaskCompleted || snap.RuntimeAvailable || len(snap.WorkNodes) != 1 || snap.WorkNodes[0].Status != StageCompleted {
		t.Fatalf("expected TaskCompleted + RuntimeAvailable=false + StageCompleted, got %#v", snap)
	}
}

func writeOfflineTestTranscript(
	t *testing.T,
	store *managed.MemoryStore,
	blobs *transcriptstore.MemoryBlobSink,
	wsID, runID, nodeID string,
	attempt int,
	epoch uint64,
) {
	t.Helper()
	w, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key:        transcriptstore.CorrelationKey{WorkspaceID: wsID, RunID: runID, NodeID: nodeID, Attempt: attempt, WriterEpoch: epoch},
		BlobSink:   blobs,
		IndexStore: store,
		StartSeq:   0,
	})
	if err != nil {
		t.Fatal(err)
	}
	frame := func(seq uint64, msg map[string]any) transcriptstore.EventRecord {
		line, _ := json.Marshal(msg)
		payload, _ := json.Marshal(map[string]any{"stream": "stdout", "line": string(line)})
		return transcriptstore.EventRecord{Seq: seq, ObservedAt: time.Now().UTC(), Stream: "stdout", Kind: "acp.frame", Payload: payload}
	}
	promptPayload, _ := json.Marshal(managed.PromptRecordPayload{Prompt: "inspect entry"})
	records := []transcriptstore.EventRecord{
		{Seq: 1, ObservedAt: time.Now().UTC(), Stream: "stdin", Kind: managed.PromptEventKind, Payload: promptPayload},
		frame(2, map[string]any{"jsonrpc": "2.0", "id": 1, "result": acp.InitializeResponse{ProtocolVersion: 1}}),
		frame(3, map[string]any{"jsonrpc": "2.0", "id": 2, "result": acp.NewSessionResponse{SessionId: "s-off"}}),
		frame(4, map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": acp.SessionNotification{SessionId: "s-off", Update: acp.UpdateAgentMessageText("offline reply")}}),
		frame(5, map[string]any{"jsonrpc": "2.0", "id": 3, "result": acp.PromptResponse{StopReason: acp.StopReasonEndTurn}}),
	}
	for _, r := range records {
		if _, err := w.Append(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}
