package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type workflowIntentActionModes struct{}

func (workflowIntentActionModes) GetTurnActionMode(context.Context, string, string, string, string) (workspaceagent.ActionMode, error) {
	return "", nil
}

func (workflowIntentActionModes) GetConversationBinding(_ context.Context, userID, conversationID string) (workspaceagent.Conversation, error) {
	return workspaceagent.Conversation{ID: conversationID, UserID: userID, WorkspaceID: "workspace-a", ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1}, nil
}
func (workflowIntentActionModes) GetUserActionMode(context.Context, string) (workspaceagent.VersionedActionMode, error) {
	return workspaceagent.VersionedActionMode{Mode: workspaceagent.ActionModeSmartApproval, Revision: 1}, nil
}
func (workflowIntentActionModes) UpdateUserActionMode(context.Context, string, workspaceagent.ActionMode, uint64) (workspaceagent.VersionedActionMode, error) {
	return workspaceagent.VersionedActionMode{}, errors.New("unused")
}
func (workflowIntentActionModes) GetWorkspaceActionMode(context.Context, string) (workspaceagent.VersionedActionMode, error) {
	return workspaceagent.VersionedActionMode{Mode: workspaceagent.ActionModeAutomatic, Revision: 1}, nil
}
func (workflowIntentActionModes) UpdateWorkspaceActionMode(context.Context, string, workspaceagent.ActionMode, uint64) (workspaceagent.VersionedActionMode, error) {
	return workspaceagent.VersionedActionMode{}, errors.New("unused")
}
func (workflowIntentActionModes) UpdateConversationActionMode(context.Context, string, string, string, workspaceagent.ActionMode, uint64) (workspaceagent.Conversation, error) {
	return workspaceagent.Conversation{}, errors.New("unused")
}

type workflowIntentTaskReader struct{}

func (workflowIntentTaskReader) Snapshot(context.Context, string, string) (taskcontract.Snapshot, error) {
	return taskcontract.Snapshot{}, errors.New("unused")
}

func TestWorkspaceAgentWorkflowIntentPassesRealTaskCreateValidation(t *testing.T) {
	proposalRepository := chattest.NewMemoryProposalRepository()
	proposals, err := workspaceagent.NewProposalService(proposalRepository)
	if err != nil {
		t.Fatal(err)
	}
	actionModes, err := workspaceagent.NewActionModeService(workflowIntentActionModes{})
	if err != nil {
		t.Fatal(err)
	}
	workflowTools, err := workspaceagent.NewWorkflowProposalTools(workspaceagent.WorkflowProposalToolsConfig{Proposals: proposals, ActionModes: actionModes, Tasks: workflowIntentTaskReader{}})
	if err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	turn := workspaceagent.Turn{
		ID: "turn-a", ConversationID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a", WorkMode: workspaceagent.WorkModeDefault,
		Model: workspaceagent.ModelLock{GatewayID: "gateway-a", GatewayRevision: 1, CredentialRevision: 1, LogicalModel: "coding", ProviderID: "openai", ModelID: "provider-model", Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1"},
	}
	resolved, _, err := workflowTools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	var prepare agentruntime.RuntimeTool
	for _, tool := range resolved {
		if tool.Definition().ProviderName() == workspaceagent.PrepareWorkflowToolName {
			prepare = tool
			break
		}
	}
	arguments := json.RawMessage(`{"executionTarget":{"kind":"sandbox_pool"},"title":"Fix login","goal":"Repair login","repository":"example/repo","baseBranch":"main","plan":"Reproduce, fix, verify"}`)
	output, err := prepare.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: workspaceagent.PrepareWorkflowToolName, Arguments: arguments})
	if err != nil {
		t.Fatal(err)
	}
	var prepared struct {
		ProposalID string `json:"proposalId"`
	}
	if json.Unmarshal(output, &prepared) != nil || prepared.ProposalID == "" {
		t.Fatalf("prepare output=%s", output)
	}
	proposal, err := proposals.Get(t.Context(), principal, turn.WorkspaceID, prepared.ProposalID)
	if err != nil {
		t.Fatal(err)
	}
	var request taskcontract.CreateRequest
	if json.Unmarshal(proposal.Payload, &request) != nil {
		t.Fatalf("proposal payload=%s", proposal.Payload)
	}
	request.CreatedByUserID = principal.SubjectID
	request.IdempotencyKey = "workspace-agent-proposal:" + proposal.ID
	request.CreationSource = &taskcontract.TaskCreationSource{Kind: "chat_proposal", ProposalID: proposal.ID, ConversationID: proposal.ConversationID, WorkspaceID: proposal.WorkspaceID, UserID: proposal.UserID}

	validated := errors.New("validated intelligent workflow intent")
	manager := &Manager{authorizeCreation: allowTaskCreationForTest, modelPolicies: allowTaskModelsForTest{}, validateFlowInputs: func(_ context.Context, actual CreateRequest) error {
		if actual.FlowID != "intelligent" || actual.FlowVersion != "auto" || actual.WorkspaceID != turn.WorkspaceID || actual.Repository != "example/repo" || actual.BaseBranch != "main" || actual.ModelRef.GatewayID != turn.Model.GatewayID || actual.ModelRef.Model != turn.Model.LogicalModel || len(actual.Documents) != 1 || actual.Documents[0].Role != "primary" {
			t.Fatalf("Task Manager received intent=%#v", actual)
		}
		return validated
	}}
	_, err = manager.Create(iam.WithPrincipal(t.Context(), principal), request)
	if !errors.Is(err, executioncore.ErrInvalidIntent) || !errors.Is(err, validated) {
		t.Fatalf("Manager.Create error=%v, want real intent validation boundary", err)
	}
}
