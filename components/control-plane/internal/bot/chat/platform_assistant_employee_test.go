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
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestPlatformAssistantEmployeeSubmissionAndRetry(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", EmployeeID: workspaceagent.PlatformAssistantEmployeeID, Text: "创建 Flow", IdempotencyKey: "first"}
	first, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil || !workspaceagent.IsPlatformAssistantAssignment(first.Turn.Instructions) {
		t.Fatalf("builtin assignment: %+v %v", first.Turn.Instructions, err)
	}
	source := workspaceagent.PlatformAssistantAssignment().Source
	if source.Name != "平台助手" || !strings.Contains(source.Content, "Task Flow") || !strings.Contains(source.Content, "确认") {
		t.Fatalf("missing builtin instructions: %+v", source)
	}
	request.EmployeeID = "other"
	if _, err = app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("same key changed recipient: %v", err)
	}
	lease, err := repository.Claim(context.Background(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}, FailureCode: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	retry := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, RetryTurnID: first.Turn.ID, Text: request.Text, IdempotencyKey: "retry"}
	changed := retry
	changed.EmployeeID = "other"
	if _, err = app.SubmitTurn(t.Context(), principal, changed); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("retry changed recipient: %v", err)
	}
	result, err := app.SubmitTurn(t.Context(), principal, retry)
	if err != nil || !workspaceagent.IsPlatformAssistantAssignment(result.Turn.Instructions) {
		t.Fatalf("retry lost builtin: %+v %v", result.Turn.Instructions, err)
	}
	repeated, err := app.SubmitTurn(t.Context(), principal, retry)
	if err != nil || repeated.Turn.ID != result.Turn.ID {
		t.Fatalf("retry replay: %+v %v", repeated.Turn, err)
	}
	ordinary, err := app.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "普通请求", IdempotencyKey: "ordinary"})
	if err != nil {
		t.Fatal(err)
	}
	retarget := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: ordinary.Conversation.ID, RetryTurnID: ordinary.Turn.ID, EmployeeID: workspaceagent.PlatformAssistantEmployeeID}
	if err = app.RestorePlatformAssistantRetryForTest(t.Context(), principal, &retarget); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("ordinary retry changed recipient: %v", err)
	}
}

func TestPlatformAssistantEmployeeRejectsHostedAndShared(t *testing.T) {
	app := &workspaceagent.Application{}
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.SubmitTurnRequest{EmployeeID: workspaceagent.PlatformAssistantEmployeeID, ConversationType: workspaceagent.ConversationTypeAssistantChat}
	if _, err := app.ResolveTurnEmployeeAssignmentForTest(t.Context(), p, request); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("hosted assignment: %v", err)
	}
	ctx, _ := sharedFixture(t)
	request.ConversationType = workspaceagent.ConversationTypeAgentSession
	if _, err := app.ResolveTurnEmployeeAssignmentForTest(ctx, p, request); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("shared assignment: %v", err)
	}
}

func TestPlatformAssistantEmployeeToolsRequireFrozenIdentity(t *testing.T) {
	f := newDiscoveryFixture(t)
	operations := &nativeAssistantOperationFixture{}
	f.worker.ConfigPtrForTest().AssistantOperations = operations
	assignment := workspaceagent.PlatformAssistantAssignment().Source
	turn := workspaceagent.Turn{Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{assignment}}}
	if _, _, err := f.worker.LocalAssistantOperationToolsForTest(t.Context(), f.principal, f.run, f.accepted, turn, agentruntime.RuntimeTool{}); err != nil || operations.calls != 1 {
		t.Fatalf("builtin tools: calls=%d err=%v", operations.calls, err)
	}
	if operations.principal.SubjectID != f.principal.SubjectID || operations.workspace != f.run.WorkspaceID || operations.conversation != f.run.ConversationID || operations.turn != f.run.TurnID {
		t.Fatal("resolver lost the parent turn scope")
	}
	turn.Instructions.Sources = append(turn.Instructions.Sources, workspaceagent.InstructionSource{Kind: "employee_assignment", ID: "other", Enabled: true})
	if _, _, err := f.worker.LocalAssistantOperationToolsForTest(t.Context(), f.principal, f.run, f.accepted, turn, agentruntime.RuntimeTool{}); err != nil || operations.calls != 1 {
		t.Fatalf("mixed identity acquired tools: %v", err)
	}
	turn.Instructions.Sources = []workspaceagent.InstructionSource{assignment, {Kind: "group_context", Enabled: true}}
	if _, _, err := f.worker.LocalAssistantOperationToolsForTest(t.Context(), f.principal, f.run, f.accepted, turn, agentruntime.RuntimeTool{}); err != nil || operations.calls != 1 {
		t.Fatalf("group acquired tools: %v", err)
	}
	turn.Instructions = nil
	if _, _, err := f.worker.LocalAssistantOperationToolsForTest(t.Context(), f.principal, f.run, f.accepted, turn, agentruntime.RuntimeTool{}); err != nil || operations.calls != 1 {
		t.Fatalf("unmentioned SkyBot acquired tools: %v", err)
	}
	assignment.Version = "2"
	turn.Instructions = &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{assignment}}
	if _, _, err := f.worker.LocalAssistantOperationToolsForTest(t.Context(), f.principal, f.run, f.accepted, turn, agentruntime.RuntimeTool{}); err != nil || operations.calls != 1 {
		t.Fatalf("unknown builtin version acquired tools: %v", err)
	}
}

func TestPlatformAssistantEmployeeUsesCurrentTurnQuestion(t *testing.T) {
	f := newDiscoveryFixture(t)
	f.worker.ConfigPtrForTest().Proposals, _ = workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	operations := &nativeAssistantOperationFixture{}
	f.worker.ConfigPtrForTest().AssistantOperations = operations
	f.accepted.Turn.Instructions = &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{workspaceagent.PlatformAssistantAssignment().Source}}
	_, prompt, closeBridge, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	if operations.calls != 1 || operations.ask != workspaceagent.NativeAskUserTool || !strings.Contains(prompt, "NATIVE_OPERATION_POLICY") || operations.principal.SubjectID != f.principal.SubjectID || operations.workspace != f.run.WorkspaceID || operations.conversation != f.run.ConversationID || operations.turn != f.run.TurnID {
		t.Fatalf("builtin question binding: %+v", operations)
	}
}

func TestProjectCoordinatorPlatformAssistantToolsAreTurnScoped(t *testing.T) {
	f := newThreadToolFixture(t)
	accepted, err := f.app.TurnsForTest().StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ProjectID: f.repo.project.ID, ConversationID: "main", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", Text: "create", IdempotencyKey: "builtin-coordinator", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	definitions := []agentruntime.RuntimeToolDefinition{}
	for _, item := range []struct {
		name string
		kind agentruntime.RuntimeToolKind
	}{
		{"platform_operations_search", agentruntime.RuntimeToolQuery}, {"platform_operation_describe", agentruntime.RuntimeToolQuery}, {"platform_operation_invoke", agentruntime.RuntimeToolCommand}, {"unrelated_command", agentruntime.RuntimeToolCommand},
	} {
		definitions = append(definitions, agentruntime.RuntimeToolDefinition{Name: item.name, Version: "v1", Kind: item.kind, Description: "fixture", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024})
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	operations := &nativeAssistantOperationFixture{tools: tools}
	bridge := &localCapabilityBridge{}
	repository := coordinatorCapabilityRepository{localEventRepository: &localEventRepository{Repository: f.repo}, projects: f.repo}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository, Principals: &capabilityPrincipalResolver{principal: f.principal}, SessionCapabilities: bridge, ProjectTools: f.app, AssistantOperations: operations}})
	worker.ConfigPtrForTest().Proposals, _ = workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	var local api.Accept
	if err = workspaceagent.ConvertLocal(accepted, &local); err != nil {
		t.Fatal(err)
	}
	local.Conversation.AgentBotID = workspaceagent.FusionBotAgentID
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: "main", TurnID: accepted.Turn.ID}
	for _, builtin := range []bool{false, true, false} {
		bridge.tools = nil
		local.Turn.Instructions = nil
		if builtin {
			local.Turn.Instructions = &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{workspaceagent.PlatformAssistantAssignment().Source}}
		}
		_, prompt, closeBridge, callErr := worker.LocalCapabilities(t.Context(), f.principal, run, local)
		if callErr != nil {
			t.Fatal(callErr)
		}
		closeBridge()
		for _, name := range []string{"platform_operations_search__v1", "platform_operation_describe__v1"} {
			verifyCoordinatorToolExposure(t, bridge.tools, name, true)
		}
		verifyCoordinatorToolExposure(t, bridge.tools, "platform_operation_invoke__v1", builtin)
		verifyCoordinatorToolExposure(t, bridge.tools, workspaceagent.ProposalResourceProviderName, builtin)
		verifyCoordinatorToolExposure(t, bridge.tools, "unrelated_command__v1", false)
		if strings.Contains(prompt, "本轮由平台助手直接处理") != builtin {
			t.Fatalf("builtin prompt: %q", prompt)
		}
	}
}

func TestPlatformAssistantEmployeeRequiresOperationResolver(t *testing.T) {
	f := newDiscoveryFixture(t)
	turn := workspaceagent.Turn{Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{workspaceagent.PlatformAssistantAssignment().Source}}}
	if _, _, err := f.worker.LocalAssistantOperationToolsForTest(t.Context(), f.principal, f.run, f.accepted, turn, agentruntime.RuntimeTool{}); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("builtin silently lost platform operations: %v", err)
	}
}
