package workspaceagent_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestLocalCapabilitiesExposeWorkflowToolsForAcceptedNativeTurn(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "规划复杂任务", IdempotencyKey: "local-workflow", PersonalMemorySnapshotID: "snapshot-a", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, WorkMode: workspaceagent.WorkModePlan})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}}); err != nil {
		t.Fatal(err)
	}
	var localAccepted api.Accept
	if err = workspaceagent.ConvertLocal(accepted, &localAccepted); err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	bridge := &localCapabilityBridge{}
	workflowTools, executor, _, _ := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: &localEventRepository{Repository: repository}, Principals: &capabilityPrincipalResolver{principal: principal}, SessionCapabilities: bridge, WorkflowTools: workflowTools}})
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, Model: native.Model{BaseURL: testModelLock.BaseURL}}
	_, prompt, close, err := worker.LocalCapabilities(t.Context(), principal, run, localAccepted)
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	for _, name := range []string{workspaceagent.PrepareWorkflowToolName, workspaceagent.StartWorkflowToolName, workspaceagent.GetWorkflowToolName, workspaceagent.CancelWorkflowToolName, workspaceagent.DeleteWorkflowToolName} {
		if tool := localTool(bridge.tools, name); tool.Definition().ProviderName() != name {
			t.Fatalf("Workflow 工具未暴露: name=%s tools=%#v", name, bridge.tools)
		}
	}
	prepare := localTool(bridge.tools, workspaceagent.PrepareWorkflowToolName)
	arguments, err := json.Marshal(workflowPrepareArguments())
	if err != nil {
		t.Fatal(err)
	}
	output, err := prepare.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: run.TurnID, WorkspaceID: run.WorkspaceID, Name: workspaceagent.PrepareWorkflowToolName, Arguments: arguments})
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err = json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	if result["status"] != string(workspaceagent.ProposalPending) || result["planPreview"] != true || executor.calls != 0 {
		t.Fatalf("plan 模式不应执行 Workflow: result=%#v calls=%d", result, executor.calls)
	}
	if !strings.Contains(prompt, "prepare_workflow") {
		t.Fatalf("Workflow 工具提示丢失: %q", prompt)
	}
}
