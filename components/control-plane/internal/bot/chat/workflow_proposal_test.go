package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type workflowActionModes struct{ mode workspaceagent.ActionMode }

func (m *workflowActionModes) GetTurnActionMode(context.Context, string, string, string, string) (workspaceagent.ActionMode, error) {
	return "", nil
}

func (m *workflowActionModes) GetConversationBinding(_ context.Context, userID, conversationID string) (workspaceagent.Conversation, error) {
	return workspaceagent.Conversation{ID: conversationID, UserID: userID, WorkspaceID: "workspace-a", ActionMode: m.mode, ActionModeRevision: 1}, nil
}
func (m *workflowActionModes) GetUserActionMode(context.Context, string) (workspaceagent.VersionedActionMode, error) {
	return workspaceagent.VersionedActionMode{Mode: m.mode, Revision: 1}, nil
}
func (m *workflowActionModes) UpdateUserActionMode(context.Context, string, workspaceagent.ActionMode, uint64) (workspaceagent.VersionedActionMode, error) {
	return workspaceagent.VersionedActionMode{}, workspaceagent.ErrInvalid
}
func (m *workflowActionModes) GetWorkspaceActionMode(context.Context, string) (workspaceagent.VersionedActionMode, error) {
	return workspaceagent.VersionedActionMode{Mode: workspaceagent.ActionModeAutomatic, Revision: 1}, nil
}
func (m *workflowActionModes) UpdateWorkspaceActionMode(context.Context, string, workspaceagent.ActionMode, uint64) (workspaceagent.VersionedActionMode, error) {
	return workspaceagent.VersionedActionMode{}, workspaceagent.ErrInvalid
}
func (m *workflowActionModes) UpdateConversationActionMode(context.Context, string, string, string, workspaceagent.ActionMode, uint64) (workspaceagent.Conversation, error) {
	return workspaceagent.Conversation{}, workspaceagent.ErrInvalid
}

type workflowTaskReader struct{ snapshot taskcontract.Snapshot }

func (reader workflowTaskReader) Snapshot(context.Context, string, string) (taskcontract.Snapshot, error) {
	return reader.snapshot, nil
}

type retryingWorkflowExecutor struct {
	calls     int
	failFirst bool
	keys      []string
	requests  []taskcontract.CreateRequest
}

func (executor *retryingWorkflowExecutor) Execute(_ context.Context, request workspaceagent.ActionExecutionRequest) (workspaceagent.ActionResult, error) {
	executor.calls++
	executor.keys = append(executor.keys, request.IdempotencyKey)
	var createRequest taskcontract.CreateRequest
	if err := json.Unmarshal(request.Payload, &createRequest); err != nil {
		return workspaceagent.ActionResult{}, err
	}
	executor.requests = append(executor.requests, createRequest)
	if executor.failFirst && executor.calls == 1 {
		return workspaceagent.ActionResult{}, errors.New("temporary task service failure")
	}
	return workspaceagent.ActionResult{ResourceKind: "task", ResourceID: "task-1", Link: "/w/workspace-a/tasks/task-1"}, nil
}

// 唯一执行位置默认为云端，启动仍遵守 ActionMode。
func TestWorkflowPrepareDefaultsToCloudSandbox(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	resolved, prompt, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	input := workflowPrepareArguments()
	delete(input, "executionTarget")
	output := callWorkflowTool(t, resolved, workspaceagent.PrepareWorkflowToolName, turn, input)
	if output["status"] != string(workspaceagent.ProposalApplied) || executor.calls != 1 || executor.requests[0].ExecutionTarget.Kind != taskcontract.ExecutionSandboxPool {
		t.Fatalf("output=%#v calls=%d requests=%#v", output, executor.calls, executor.requests)
	}
	if strings.Contains(prompt, "必须调用 skymythos_ask_user__v1 询问") || !workflowToolByName(t, resolved, workspaceagent.PrepareWorkflowToolName).ValidateOutput(output) {
		t.Fatalf("unexpected prompt or output: %s %#v", prompt, output)
	}
}

func TestWorkflowPlanModeNeverExecutesEvenWhenActionModeIsAutomatic(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	turn.WorkMode = workspaceagent.WorkModePlan
	resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	output := callWorkflowTool(t, resolved, workspaceagent.PrepareWorkflowToolName, turn, workflowPrepareArguments())
	if output["status"] != string(workspaceagent.ProposalPending) || output["planPreview"] != true || executor.calls != 0 {
		t.Fatalf("output=%#v executor calls=%d", output, executor.calls)
	}
	proposalID := output["proposalId"].(string)
	start := callWorkflowTool(t, resolved, workspaceagent.StartWorkflowToolName, turn, map[string]any{"proposalId": proposalID})
	if start["status"] != string(workspaceagent.ProposalPending) || executor.calls != 0 {
		t.Fatalf("start=%#v executor calls=%d", start, executor.calls)
	}
}

func TestWorkflowAutomaticExecutionIsIdempotentAndReportsTaskStatus(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	first := callWorkflowTool(t, resolved, workspaceagent.PrepareWorkflowToolName, turn, workflowPrepareArguments())
	second := callWorkflowTool(t, resolved, workspaceagent.PrepareWorkflowToolName, turn, workflowPrepareArguments())
	if first["proposalId"] != second["proposalId"] || first["taskId"] != "task-1" || second["taskId"] != "task-1" || executor.calls != 1 || executor.requests[0].FlowID != "intelligent" || executor.requests[0].FlowVersion != "auto" || executor.requests[0].ModelRef.Model != testModelLock.LogicalModel || executor.requests[0].ModelRef.Model == testModelLock.ModelID {
		t.Fatalf("first=%#v second=%#v calls=%d", first, second, executor.calls)
	}
	status := callWorkflowTool(t, resolved, workspaceagent.GetWorkflowToolName, turn, map[string]any{"proposalId": first["proposalId"]})
	if status["taskStatus"] != string(taskcontract.TaskRunning) || len(status["workNodes"].([]any)) != 1 || executor.calls != 1 {
		t.Fatalf("status=%#v executor calls=%d", status, executor.calls)
	}
	started := callWorkflowTool(t, resolved, workspaceagent.StartWorkflowToolName, turn, map[string]any{"proposalId": first["proposalId"]})
	if started["status"] != string(workspaceagent.ProposalApplied) || started["taskId"] != first["taskId"] || executor.calls != 1 {
		t.Fatalf("already applied proposal must retain its task: started=%#v executor calls=%d", started, executor.calls)
	}
}

func TestWorkflowProposalIdempotencyUsesCanonicalTaskIntent(t *testing.T) {
	service, _ := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	base := workspaceagent.ProposeActionRequest{ConversationID: "conversation-a", TurnID: "turn-a", WorkspaceID: "workspace-a", UserID: "user-a", Kind: workspaceagent.ActionTaskCreate, Summary: "Fix login"}
	base.Payload = json.RawMessage(`{"workspaceId":"workspace-a","title":"Fix login","repository":"example/repo","baseBranch":"main","modelRef":{"gatewayId":"gateway-a","model":"coding"},"documents":[{"kind":"markdown","role":"primary","title":"Workflow goal and plan preview","source":"inline","version":"1","content":"goal and plan"}],"flowId":"intelligent","flowVersion":"auto","workItems":[]}`)
	first, err := service.ProposeWorkflowForTest(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	base.Payload = json.RawMessage(`{"workItems":[],"documents":[{"content":"goal and plan","version":"1","source":"inline","title":"Workflow goal and plan preview","role":"primary","kind":"markdown"}],"modelRef":{"model":"coding","gatewayId":"gateway-a"},"baseBranch":"main","repository":"example/repo","flowVersion":"auto","flowId":"intelligent","title":"Fix login","workspaceId":"workspace-a"}`)
	second, err := service.ProposeWorkflowForTest(t.Context(), base)
	if err != nil || second.ID != first.ID {
		t.Fatalf("first=%s second=%s err=%v", first.ID, second.ID, err)
	}
	base.Payload = append(json.RawMessage(`{"workspaceId":"workspace-a","title":"Fix login","repository":"example/repo","baseBranch":"main","flowId":"intelligent","flowVersion":"auto","modelRef":{"gatewayId":"gateway-a","model":"coding"},"documents":[{"kind":"markdown","role":"primary","title":"Workflow goal and plan preview","source":"inline","version":"1","content":"`), make([]byte, 65<<10)...)
	if _, err = service.ProposeWorkflowForTest(t.Context(), base); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("oversized payload error=%v", err)
	}
}

func TestWorkflowSmartApprovalWaitsForManualDecision(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeSmartApproval, false)
	resolved, _, _ := tools.ResolveTurnTools(t.Context(), principal, turn)
	pending := callWorkflowTool(t, resolved, workspaceagent.PrepareWorkflowToolName, turn, workflowPrepareArguments())
	if pending["requiresApproval"] != true || executor.calls != 0 {
		t.Fatalf("pending=%#v calls=%d", pending, executor.calls)
	}
	proposal, err := tools.ConfigPtrForTest().Proposals.Decide(t.Context(), principal, workspaceagent.DecideProposalRequest{WorkspaceID: turn.WorkspaceID, ProposalID: pending["proposalId"].(string), Decision: workspaceagent.ProposalApprove, ExpectedRevision: 1, IdempotencyKey: "ui-approval"})
	if err != nil || proposal.Status != workspaceagent.ProposalApplied || executor.calls != 1 {
		t.Fatalf("proposal=%#v err=%v calls=%d", proposal, err, executor.calls)
	}
}

func TestWorkflowApprovalRetriesExecutionWithStableKey(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeSmartApproval, true)
	resolved, _, _ := tools.ResolveTurnTools(t.Context(), principal, turn)
	pending := callWorkflowTool(t, resolved, workspaceagent.PrepareWorkflowToolName, turn, workflowPrepareArguments())
	request := workspaceagent.DecideProposalRequest{WorkspaceID: turn.WorkspaceID, ProposalID: pending["proposalId"].(string), Decision: workspaceagent.ProposalApprove, ExpectedRevision: 1, IdempotencyKey: "first-ui-request"}
	if _, err := tools.ConfigPtrForTest().Proposals.Decide(t.Context(), principal, request); err == nil {
		t.Fatal("first approval should surface executor failure")
	}
	request.IdempotencyKey = "retry-ui-request"
	proposal, err := tools.ConfigPtrForTest().Proposals.Decide(t.Context(), principal, request)
	if err != nil || proposal.Status != workspaceagent.ProposalApplied || executor.calls != 2 || executor.keys[0] != executor.keys[1] || executor.keys[0] != workspaceagent.WorkflowExecutionKey(proposal.ID) {
		t.Fatalf("proposal=%#v err=%v calls=%d keys=%v", proposal, err, executor.calls, executor.keys)
	}
}

func TestWorkflowStartRejectsProposalFromAnotherConversation(t *testing.T) {
	tools, _, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeSmartApproval, false)
	resolved, _, _ := tools.ResolveTurnTools(t.Context(), principal, turn)
	pending := callWorkflowTool(t, resolved, workspaceagent.PrepareWorkflowToolName, turn, workflowPrepareArguments())
	other := turn
	other.ID, other.ConversationID = "turn-b", "conversation-b"
	otherTools, _, _ := tools.ResolveTurnTools(t.Context(), principal, other)
	tool := workflowToolByName(t, otherTools, workspaceagent.StartWorkflowToolName)
	arguments, _ := json.Marshal(map[string]any{"proposalId": pending["proposalId"]})
	_, err := tool.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: other.ID, WorkspaceID: other.WorkspaceID, Name: workspaceagent.StartWorkflowToolName, Arguments: arguments})
	if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("cross-conversation start error=%v", err)
	}
	originalTool := workflowToolByName(t, resolved, workspaceagent.StartWorkflowToolName)
	_, err = originalTool.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "forged-turn", WorkspaceID: turn.WorkspaceID, Name: workspaceagent.StartWorkflowToolName, Arguments: arguments})
	if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("forged turn error=%v", err)
	}
	if _, _, err = tools.ResolveTurnTools(t.Context(), iam.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}, turn); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("cross-user resolution error=%v", err)
	}
}

func TestWorkflowPrepareRejectsLocalTargetBeforeCreatingProposal(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	turn.Model = workspaceagent.ModelLock{LocalMachineID: "machine-a", ProviderID: "local-cli", ModelID: "local-default", LogicalModel: "local-default"}
	input := workflowPrepareArguments()
	input["workspaceId"] = turn.WorkspaceID
	input["executionTarget"] = map[string]any{"kind": "local_machine", "machineId": "machine-a"}
	raw, _ := json.Marshal(input)
	if _, err := tools.PrepareForTest(t.Context(), principal, turn, raw); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("local target error=%v", err)
	}
	if executor.calls != 0 {
		t.Fatalf("unexpected calls=%d", executor.calls)
	}
}

func TestLocalWorkflowPrepareRejectsMissingModelAndForgedMachine(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	turn.ID, turn.Model = "turn-local", workspaceagent.ModelLock{LocalMachineID: "machine-a", ProviderID: "local-cli", ModelID: "local-default", LogicalModel: "local-default"}
	resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	prepare := workflowToolByName(t, resolved, workspaceagent.PrepareWorkflowToolName)
	call := func(input map[string]any) error {
		payload, _ := json.Marshal(input)
		_, err := prepare.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: workspaceagent.PrepareWorkflowToolName, Arguments: payload})
		return err
	}
	input := workflowPrepareArguments()
	input["workspaceId"] = turn.WorkspaceID
	missingPayload, _ := json.Marshal(input)
	_, detailedErr := tools.PrepareForTest(t.Context(), principal, turn, missingPayload)
	if !errors.Is(detailedErr, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing model detail=%v", detailedErr)
	}
	if err = call(input); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("missing model tool error=%v", err)
	}
	input["modelRef"] = map[string]any{"gatewayId": "gateway", "model": "coding"}
	input["executionTarget"] = map[string]any{"kind": "local_machine", "machineId": "machine-b"}
	if err = call(input); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("foreign machine error=%v", err)
	}
	input["executionTarget"] = map[string]any{"kind": "sandbox_pool", "machineId": "machine-a"}
	if err = call(input); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("invalid pool target error=%v", err)
	}
	if executor.calls != 0 {
		t.Fatalf("invalid proposals executed: %d", executor.calls)
	}
}

func TestCloudWorkflowPrepareRejectsUnboundLocalTarget(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	input := workflowPrepareArguments()
	input["executionTarget"] = map[string]any{"kind": "local_machine", "machineId": "machine-a"}
	payload, _ := json.Marshal(input)
	_, err = workflowToolByName(t, resolved, workspaceagent.PrepareWorkflowToolName).Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: workspaceagent.PrepareWorkflowToolName, Arguments: payload})
	if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || executor.calls != 0 {
		t.Fatalf("cloud local target error=%v calls=%d", err, executor.calls)
	}
}

func TestWorkflowOutputRejectsInvalidPersistedTarget(t *testing.T) {
	proposal := workspaceagent.ActionProposal{Payload: json.RawMessage(`{"executionTarget":{"kind":"local_machine"}}`)}
	if _, err := workspaceagent.WorkflowProposalTarget(proposal); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invalid target error=%v", err)
	}
}

func newWorkflowTestTools(t *testing.T, mode workspaceagent.ActionMode, failFirst bool) (*workspaceagent.WorkflowProposalTools, *retryingWorkflowExecutor, workspaceagent.Turn, iam.Principal) {
	t.Helper()
	proposals, _ := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	executor := &retryingWorkflowExecutor{failFirst: failFirst}
	if err := proposals.SetActionExecutor(executor); err != nil {
		t.Fatal(err)
	}
	actionModes, _ := workspaceagent.NewActionModeService(&workflowActionModes{mode: mode})
	reader := workflowTaskReader{snapshot: taskcontract.Snapshot{TaskID: "task-1", Status: taskcontract.TaskRunning, WorkNodes: []taskcontract.StageSnapshot{{ID: "implement", Title: "Implement", Status: taskcontract.StageRunning, Attempt: 1}}}}
	management := &workflowManagementRecorder{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}
	tools, err := workspaceagent.NewWorkflowProposalTools(workspaceagent.WorkflowProposalToolsConfig{Proposals: proposals, ActionModes: actionModes, Tasks: reader, TaskControl: management, TaskDeleter: management, Principals: management})
	if err != nil {
		t.Fatal(err)
	}
	turn := workspaceagent.Turn{ID: "turn-a", ConversationID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a", WorkMode: workspaceagent.WorkModeDefault, Model: testModelLock, CreatedAt: time.Now()}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	return tools, executor, turn, principal
}

func workflowPrepareArguments() map[string]any {
	return map[string]any{"executionTarget": map[string]any{"kind": "sandbox_pool"}, "title": "Fix login", "goal": "Repair the login flow", "repository": "example/repo", "baseBranch": "main", "plan": "1. Reproduce\n2. Fix\n3. Verify"}
}

func callWorkflowTool(t *testing.T, tools []agentruntime.RuntimeTool, name string, turn workspaceagent.Turn, input map[string]any) map[string]any {
	t.Helper()
	tool := workflowToolByName(t, tools, name)
	arguments, _ := json.Marshal(input)
	output, err := tool.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: name, Arguments: arguments})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err = json.Unmarshal(output, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func workflowToolByName(t *testing.T, tools []agentruntime.RuntimeTool, name string) agentruntime.RuntimeTool {
	t.Helper()
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			return tool
		}
	}
	t.Fatalf("tool %s not found", name)
	return agentruntime.RuntimeTool{}
}

func TestWorkflowModelResolutionFailureDoesNotCreateOrSwitchTarget(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	turn.Model = workspaceagent.ModelLock{LocalMachineID: "machine-a", ProviderID: "local-cli", ModelID: "local-default", LogicalModel: "local-default"}
	tools.ConfigPtrForTest().DefaultModel = func(context.Context) (workspaceagent.ModelLock, error) {
		return workspaceagent.ModelLock{}, errors.New("platform unavailable")
	}

	for _, target := range []taskcontract.ExecutionTarget{{Kind: taskcontract.ExecutionSandboxPool}, {Kind: taskcontract.ExecutionLocalMachine, MachineID: "machine-a"}} {
		input := workflowPrepareArguments()
		input["workspaceId"] = turn.WorkspaceID
		input["executionTarget"] = target
		raw, _ := json.Marshal(input)
		if _, err := tools.PrepareForTest(t.Context(), principal, turn, raw); err == nil {
			t.Fatalf("target=%#v unexpectedly prepared", target)
		}
	}
	if executor.calls != 0 {
		t.Fatal("failed resolution started a task")
	}
}

func TestWorkflowCannotStartHistoricalPendingLocalProposal(t *testing.T) {
	tools, executor, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	proposal := workspaceagent.ActionProposal{ID: "old-local", Status: workspaceagent.ProposalPending, Payload: json.RawMessage(`{"workspaceId":"workspace-a","executionTarget":{"kind":"local_machine","machineId":"old-machine"}}`)}
	if _, err := tools.MaybeExecuteForTest(t.Context(), principal, turn, proposal); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || executor.calls != 0 {
		t.Fatalf("err=%v calls=%d", err, executor.calls)
	}
}
