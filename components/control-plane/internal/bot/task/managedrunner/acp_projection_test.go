package managedrunner_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	acp "github.com/coder/acp-go-sdk"
)

func TestWatchExecutionProjectsLegacyAndPromptACPEventsAndCAS(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-proj", ClientConfig: e2bclient.Config{APIURL: srv.URL},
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
	client, err := managedrunner.NewClient(managedrunner.ClientConfig{
		Pool: pool, Orchestrator: orch, ClusterID: "e2b-proj", SandboxID: "sbx-gone",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()

	_, _, err = store.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-p", RunID: "task-p", Domain: managed.DomainTask, ClusterID: "e2b-proj",
		Nodes: []managed.NodeSpec{
			{ID: "n1", RuntimeID: "codex", Prompt: "legacy prompt", Model: managed.ModelSpec{ModelID: "gpt-5"}},
			{ID: "n2", RuntimeID: "claude", Prompt: "second prompt", DependsOn: []string{"n1"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, _, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	// Node 1 simulates legacy transcript (no acp.prompt, only acp.frame + CAS large message).
	writeACPFrames(t, store, blobs, "ws-p", "task-p", "n1", 1, rec.WriterEpoch, 0, []transcriptstore.EventRecord{
		{Seq: 1, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "result": acp.InitializeResponse{ProtocolVersion: 1}})},
		{Seq: 2, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "id": 2, "result": acp.NewSessionResponse{SessionId: "s-n1"}})},
		{Seq: 3, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": acp.SessionNotification{SessionId: "s-n1", Update: acp.UpdateUserMessageText("legacy prompt")}})},
		{Seq: 4, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": acp.SessionNotification{SessionId: "s-n1", Update: acp.UpdateAgentThoughtText("thinking...")}})},
		{Seq: 5, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": acp.SessionNotification{SessionId: "s-n1", Update: acp.StartToolCall("call-1", "read README", acp.WithStartRawInput(map[string]any{"path": "README.md"}))}})},
		{Seq: 6, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": acp.SessionNotification{SessionId: "s-n1", Update: acp.UpdateToolCall("call-1", acp.WithUpdateStatus(acp.ToolCallStatusCompleted), acp.WithUpdateRawOutput(map[string]any{"ok": true}))}})},
		{Seq: 7, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": acp.SessionNotification{SessionId: "s-n1", Update: acp.UpdateAgentMessageText(strings.Repeat("large-answer ", 2000))}})},
		{Seq: 8, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "id": 3, "result": acp.PromptResponse{StopReason: acp.StopReasonEndTurn}})},
		{Seq: 9, Stream: "stderr", Kind: "acp.frame", Payload: []byte(`{"stream":"stderr","line":"noisy stderr"}`)},
	})

	// Node 2 simulates explicit acp.prompt + failed turn.
	promptPayload, _ := json.Marshal(managed.PromptRecordPayload{Prompt: "second prompt"})
	writeACPFrames(t, store, blobs, "ws-p", "task-p", "n2", 1, rec.WriterEpoch, 9, []transcriptstore.EventRecord{
		{Seq: 10, Stream: "stdin", Kind: managed.PromptEventKind, Payload: promptPayload},
		{Seq: 11, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "result": acp.InitializeResponse{ProtocolVersion: 1}})},
		{Seq: 12, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "id": 2, "result": acp.NewSessionResponse{SessionId: "s-n2"}})},
		{Seq: 13, Stream: "stdout", Kind: "acp.frame", Payload: acpFrameJSON(map[string]any{"jsonrpc": "2.0", "id": 3, "error": map[string]any{"code": -32000, "message": "model timeout"}})},
	})

	if err := store.FailRun(t.Context(), "ws-p", "task-p", rec.WriterEpoch, "model timeout", managed.RunResult{
		Nodes: map[string]managed.NodeResult{
			"n1": {NodeID: "n1", Attempt: 1, State: string(managed.StateCompleted), ACPSessionID: "s-n1"},
			"n2": {NodeID: "n2", Attempt: 1, State: string(managed.StateFailed), ACPSessionID: "s-n2", Error: "model timeout"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	sub, err := client.WatchExecution(t.Context(), runnerport.WatchExecutionRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-p", TaskID: "task-p"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []runnerport.Event
	for ev := range sub.Events {
		got = append(got, ev)
	}

	var types []string
	var sawLargeAnswer, sawEchoDup, sawStderr bool
	for _, ev := range got {
		if ev.Session == nil {
			types = append(types, string(ev.Type))
			continue
		}
		types = append(types, ev.Session.EventType)
		if ev.Session.EventType == "session.assistant_message" && strings.HasPrefix(ev.Session.Message, "large-answer") {
			sawLargeAnswer = len(ev.Session.Message) > 16*1024
		}
		if ev.WorkNodeID == "n1" && ev.Session.EventType == "session.user_message" && ev.Sequence == 3 {
			sawEchoDup = true
		}
		if strings.Contains(ev.Session.Message, "noisy stderr") {
			sawStderr = true
		}
	}
	if !sawLargeAnswer || sawEchoDup || sawStderr {
		t.Fatalf("unexpected projection flags large=%v echoDup=%v stderr=%v types=%v", sawLargeAnswer, sawEchoDup, sawStderr, types)
	}
	wantTypes := []string{
		"session.user_message", "session.started", "session.reasoning",
		"session.tool.started", "session.tool.completed", "session.assistant_message", "session.turn.completed",
		"session.user_message", "session.turn.started", "session.started", "session.turn.failed",
		string(runnerport.EventTaskFailed),
	}
	if strings.Join(types, ",") != strings.Join(wantTypes, ",") {
		t.Fatalf("projected types = %v, want %v", types, wantTypes)
	}

	// Resuming from afterSeq=2 keeps sessionID from seq 2 and suppresses seq 3 echo duplicate.
	resumeSub, err := client.WatchExecution(t.Context(), runnerport.WatchExecutionRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-p", TaskID: "task-p"},
		AfterSequence:  2,
	})
	if err != nil {
		t.Fatal(err)
	}
	var firstResumed runnerport.Event
	for ev := range resumeSub.Events {
		if firstResumed.Sequence == 0 {
			firstResumed = ev
		}
	}
	if firstResumed.Sequence != 4 || firstResumed.Session == nil || firstResumed.Session.SessionID != "s-n1" {
		t.Fatalf("unexpected resumed first event = %#v", firstResumed)
	}
}

func TestProjectExecutionLeavesUnstartedNodesPendingOnFailure(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "c1", ClientConfig: e2bclient.Config{APIURL: srv.URL}})
	store := managed.NewMemoryStore()
	orch, _ := managed.NewOrchestrator(managed.Config{Pool: pool, Store: store, Blobs: transcriptstore.NewMemoryBlobSink()})
	client, _ := managedrunner.NewClient(managedrunner.ClientConfig{Pool: pool, Orchestrator: orch, ClusterID: "c1", SandboxID: "s1"})
	defer func() { _ = client.Close() }()

	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "task-5", Domain: managed.DomainTask, ClusterID: "c1",
		Nodes: []managed.NodeSpec{{ID: "n1"}, {ID: "n2", DependsOn: []string{"n1"}}, {ID: "n3", DependsOn: []string{"n2"}}},
	})
	rec, _, _ := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	_ = store.SaveCheckpoint(t.Context(), "ws", "task-5", rec.WriterEpoch, managed.Checkpoint{
		DAGState: map[string]dagengine.State{"n1": dagengine.Failed},
	})
	_ = store.FailRun(t.Context(), "ws", "task-5", rec.WriterEpoch, "n1 failed", managed.RunResult{
		Nodes: map[string]managed.NodeResult{
			"n1": {NodeID: "n1", Attempt: 1, State: string(managed.StateFailed), Error: "boom"},
		},
	})

	exec, err := client.GetExecution(t.Context(), runnerport.ExecutionScope{WorkspaceID: "ws", TaskID: "task-5"})
	if err != nil {
		t.Fatal(err)
	}
	if exec.WorkNodes[0].Status != runnerport.StageFailed || exec.WorkNodes[1].Status != runnerport.StagePending || exec.WorkNodes[2].Status != runnerport.StagePending {
		t.Fatalf("unexpected node statuses = %#v", exec.WorkNodes)
	}
}

func writeACPFrames(
	t *testing.T,
	store *managed.MemoryStore,
	blobs *transcriptstore.MemoryBlobSink,
	ws, runID, nodeID string,
	attempt int,
	epoch uint64,
	startSeq uint64,
	records []transcriptstore.EventRecord,
) {
	t.Helper()
	w, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key:        transcriptstore.CorrelationKey{WorkspaceID: ws, RunID: runID, NodeID: nodeID, Attempt: attempt, WriterEpoch: epoch},
		BlobSink:   blobs,
		IndexStore: store,
		StartSeq:   startSeq,
	})
	if err != nil {
		t.Fatal(err)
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

func acpFrameJSON(msg map[string]any) []byte {
	line, _ := json.Marshal(msg)
	payload, _ := json.Marshal(map[string]any{"stream": "stdout", "line": string(line)})
	return payload
}
