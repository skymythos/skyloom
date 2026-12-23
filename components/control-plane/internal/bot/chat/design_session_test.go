package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestDesignEventTrackerCheckpointsToolOutcomeAndAdvancesLease(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "rename flow", IdempotencyKey: "design-1", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256, DesignSession: &workspaceagent.DesignSession{ID: "session-a", AssetKind: workspaceagent.DesignAssetFlow, AssetName: "delivery", BaseRevision: 1}})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	running, _, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "apply_flow_design_changes", Version: "v1", Description: "Apply the bound flow change.", InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["status","assetKind","assetName"],"properties":{"status":{"type":"string"},"assetKind":{"type":"string"},"assetName":{"type":"string"}},"additionalProperties":false}`), Timeout: time.Second, MaxOutputBytes: 4096}
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, _ agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{"status":"applied","assetKind":"flow","assetName":"delivery"}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	tracker, err := workspaceagent.NewDesignEventTracker(repository, running, tools)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tracker.ToolsForTest()[0].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: accepted.Turn.ID, WorkspaceID: "workspace-a", Name: "apply_flow_design_changes__v1", Arguments: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	finalLease := tracker.CurrentLeaseForTest()
	if finalLease.Turn.Revision != running.Turn.Revision+1 {
		t.Fatalf("tracked revision = %d, want %d", finalLease.Turn.Revision, running.Turn.Revision+1)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range detail.Events {
		found = found || event.Type == workspaceagent.EventDesignChangeApplied
	}
	if !found {
		t.Fatalf("events = %#v", detail.Events)
	}
}
