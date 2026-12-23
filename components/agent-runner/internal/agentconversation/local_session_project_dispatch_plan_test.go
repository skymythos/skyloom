package agentconversation

import (
	"encoding/json"
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func openProjectDispatchPlanMCP(t *testing.T, workMode, phase string) (dispatchRunnerFixture, *mcp.ClientSession, *atomic.Int32) {
	t.Helper()
	f := newDispatchRunnerFixture(t)
	f.source.WorkMode = workMode
	if _, err := f.store.db.ExecContext(t.Context(), `UPDATE turns SET document=json_set(document,'$.workMode',?) WHERE id=?`, workMode, f.source.ID); err != nil {
		t.Fatal(err)
	}
	record := f.record(t, "plan-work")
	record.SourceMessageID = f.source.MessageID
	record.Operation.Phase = phase
	if phase == "planned" {
		record.Operation.ThreadID = ""
		record.Operation.RequestSHA256 = ""
	}
	var allowed atomic.Bool
	allowed.Store(true)
	preparations := &atomic.Int32{}
	grant := &native.SessionTools{
		Version:       native.SessionToolsDispatchVersion,
		Tools:         []string{native.SessionToolProjectThreadDispatch},
		Dispatch:      &f.authority,
		Authorization: dispatchAuthorizationFixture(t, record, &allowed, preparations),
	}
	server := &Server{store: f.store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), native.RunRequest{
		WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID,
		RuntimeGeneration: 7, SessionTools: grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeTools)
	client := sessionToolClient(t, request.MCPServers[0])
	t.Cleanup(func() { _ = client.Close() })
	return f, client, preparations
}

func TestRunnerDispatchMCPPlanReturnsUnpersistedPlannedOperation(t *testing.T) {
	t.Parallel()
	f, client, preparations := openProjectDispatchPlanMCP(t, "plan", "planned")
	args := map[string]any{
		"workItemId": "plan-work", "operationRevision": 1, "objective": "实现任务",
		"acceptanceCriteria": []string{"通过验证"}, "repositories": []string{}, "runtimeId": "codex",
	}
	result := callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var operation api.ProjectDispatchOperation
	if err = json.Unmarshal(raw, &operation); err != nil || operation.Phase != "planned" || operation.ThreadID != "" || operation.RequestSHA256 != "" {
		t.Fatalf("planned operation: %s %v", raw, err)
	}
	value, err := f.call(t.Context(), api.DispatchList, api.ProjectDispatchCommand{})
	if err != nil || len(value.([]api.ProjectDispatchRecord)) != 0 {
		t.Fatalf("planned intent persisted: %+v %v", value, err)
	}
	if preparations.Load() != 1 {
		t.Fatalf("prepare calls: %d", preparations.Load())
	}
}

func TestRunnerDispatchMCPRejectsPlanPhaseMismatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, workMode, phase string
	}{
		{name: "plan without planned phase", workMode: "plan", phase: "pending_capacity"},
		{name: "planned phase outside plan mode", workMode: "", phase: "planned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, client, preparations := openProjectDispatchPlanMCP(t, tc.workMode, tc.phase)
			args := map[string]any{
				"workItemId": "plan-work", "operationRevision": 1, "objective": "实现任务",
				"acceptanceCriteria": []string{"通过验证"}, "repositories": []string{}, "runtimeId": "codex",
			}
			callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, true)
			value, err := f.call(t.Context(), api.DispatchList, api.ProjectDispatchCommand{})
			if err != nil || len(value.([]api.ProjectDispatchRecord)) != 0 {
				t.Fatalf("mismatched phase persisted: %+v %v", value, err)
			}
			if preparations.Load() != 1 {
				t.Fatalf("prepare calls: %d", preparations.Load())
			}
		})
	}
}
