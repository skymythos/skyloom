package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnercontract "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type assistantDelegationRuntimeFunc func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error)

type countingAssistantModels struct{ locks int }

func (m *countingAssistantModels) Lock(context.Context) (workspaceagent.ModelLock, error) {
	m.locks++
	return workspaceagent.ModelLock{}, nil
}

func (m *countingAssistantModels) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return modelconfig.FrozenModel{}, nil
}

func (run assistantDelegationRuntimeFunc) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return run(ctx, request)
}

type assistantDelegationFixture struct {
	app        *workspaceagent.Application
	worker     *workspaceagent.Worker
	principal  identity.Principal
	principals *capabilityPrincipalResolver
	repository *chattest.MemoryRepository
	service    *workspaceagent.Service
	tracker    *workspaceagent.DesignEventTracker
	queryCalls []string
}

func newAssistantDelegationFixture(t *testing.T) *assistantDelegationFixture {
	t.Helper()
	f := &assistantDelegationFixture{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}
	f.repository = chattest.NewMemoryRepository()
	f.service, _ = workspaceagent.New(f.repository)
	f.principals = &capabilityPrincipalResolver{principal: f.principal}
	page, err := workspaceagent.NewAssistantPageResourceQueryTool(assistantPageQueryServiceFunc(func(_ context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
		if principal.SubjectID != f.principal.SubjectID || request.WorkspaceID != "workspace-a" {
			t.Fatal("lost query identity")
		}
		f.queryCalls = append(f.queryCalls, "page:"+request.ID)
		return workspaceagent.AssistantPageResourceDiagnostic{Outcome: "found", Kind: request.Kind, ID: request.ID, Title: "Task", Status: "failed", NextSteps: []string{}}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	logs, err := workspaceagent.NewAssistantTaskLogsQueryTool(assistantLogsQueryFunc(func(_ context.Context, _ identity.Principal, request runnercontract.DiagnosticLogsRequest) (workspaceagent.AssistantTaskLogsResult, error) {
		f.queryCalls = append(f.queryCalls, "logs:"+request.Source)
		return workspaceagent.AssistantTaskLogsResult{Outcome: "found", Diagnostic: runnercontract.DiagnosticLogs{TaskID: request.TaskID, WorkNodeID: request.WorkNodeID, Attempt: request.Attempt, Generation: request.Generation, Logs: []runnercontract.DiagnosticLog{{Source: request.Source, Scope: "attempt", Name: "stderr", Text: "Claude Code exited with code 1; fusion-agent-bridge: EOF"}}}, Limitations: []string{}, NextSteps: []string{}}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	queries, err := workspaceagent.NewQueryToolRegistry(page, logs)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, _ := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: workspaceagent.AssistantPageResourceToolName, Version: "v1"}, workspaceagent.QueryToolRef{Name: workspaceagent.AssistantTaskLogsToolName, Version: "v1"})
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	models := workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://assistant.invalid/v1", APIKey: "assistant-model-secret", Model: "platform-assistant-model", Capabilities: modelv1.Capabilities{MaxOutputTokens: 8192}}}
	f.app, err = workspaceagent.NewApplication(f.service, contexts, models)
	if err != nil {
		t.Fatal(err)
	}
	err = f.app.SetSidecar(workspaceagent.SidecarConfig{Runtime: &sidecarRuntime{}, QueryTools: queries, ToolAuthorizer: authorizer, DelegationPrincipals: f.principals, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: time.Minute}})
	if err != nil {
		t.Fatal(err)
	}
	f.worker = workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: f.repository, Principals: f.principals, QueryTools: queries, ToolAuthorizer: authorizer, PlatformAssistant: f.app}})
	f.nextTurn(t, "")
	return f
}

func (f *assistantDelegationFixture) nextTurn(t *testing.T, conversationID string) {
	t.Helper()
	accepted, err := f.service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: conversationID, RuntimeID: "codex", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "分析任务失败", IdempotencyKey: "input-" + conversationID, Model: testModelLock, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := f.repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = f.repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil || lease.Turn.ID != accepted.Turn.ID {
		t.Fatalf("running turn: %#v, %v", lease, err)
	}
	f.tracker = workspaceagent.NewDesignEventTrackerForTest(workspaceagent.TestDesignEventTracker{Repository: f.repository, Lease: lease})
}

func (f *assistantDelegationFixture) request() workspaceagent.PlatformAssistantDelegationRequest {
	turn := f.tracker.CurrentLeaseForTest().Turn
	return workspaceagent.PlatformAssistantDelegationRequest{WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID, TurnID: turn.ID, Receipt: agentbotv1.PlatformAssistantReceipt{DelegationID: "delegation-a", Status: "running", Question: "分析任务失败", Target: &agentbotv1.PlatformAssistantTarget{Kind: "task", ID: "task-a", WorkNodeID: "node-a", Attempt: 4, Generation: 1}}}
}

func (f *assistantDelegationFixture) tool(t *testing.T) agentruntime.RuntimeTool {
	t.Helper()
	tools, prompt, err := f.worker.SessionToolsForTest(identity.WithPrincipal(t.Context(), f.principal), f.principal, f.tracker, workspaceagent.DevelopmentToolProfile)
	tools = businessTools(t, tools)
	if err != nil || len(tools) != 1 || tools[0].Definition().ProviderName() != workspaceagent.PlatformAssistantDelegateToolName || !strings.Contains(prompt, "不得自行猜测") {
		t.Fatalf("Bot capabilities: %#v, %q, %v", tools, prompt, err)
	}
	return tools[0]
}

func (f *assistantDelegationFixture) call(t *testing.T, input string) agentbotv1.PlatformAssistantReceipt {
	t.Helper()
	turn := f.tracker.CurrentLeaseForTest().Turn
	tool := f.tool(t)
	output, err := tool.Execute(identity.WithPrincipal(t.Context(), f.principal), agentruntime.RuntimeToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: workspaceagent.PlatformAssistantDelegateToolName, Arguments: json.RawMessage(input)})
	if err != nil || !tool.ValidateOutput(mustJSONValue(t, output)) {
		t.Fatalf("delegation tool: %s, %v", output, err)
	}
	var receipt agentbotv1.PlatformAssistantReceipt
	if err = json.Unmarshal(output, &receipt); err != nil {
		t.Fatal(err)
	}
	return receipt
}

// Bot 只委托；两个实际诊断查询都在独立助手 Runtime 内发生，父原生会话不被调用。
func TestPlatformAssistantDelegationUsesIndependentModelAndEvidence(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	var captured agentruntime.RuntimeRequest
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		captured = request
		if len(request.AdditionalTools) != 2 {
			t.Fatal("assistant did not receive evidence tools")
		}
		for _, call := range []agentruntime.RuntimeToolCall{
			{Name: workspaceagent.AssistantPageResourceToolName + "__v1", Arguments: json.RawMessage(`{"kind":"task","id":"task-a"}`)},
			{Name: workspaceagent.AssistantTaskLogsToolName + "__v1", Arguments: json.RawMessage(`{"taskId":"task-a","workNodeId":"node-a","source":"attempt_error","attempt":4,"generation":1}`)},
		} {
			call.TurnID, call.WorkspaceID = request.TurnID, request.WorkspaceID
			if _, err := localTool(request.AdditionalTools, call.Name).Execute(ctx, call); err != nil {
				t.Fatal(err)
			}
		}
		return agentruntime.RuntimeResult{Text: "已确认会话启动失败；EOF 是退出表现，底层原因待查。assistant-model-secret"}, nil
	})
	receipt := f.call(t, `{"question":"分析任务失败","target":{"kind":"task","id":"task-a","workNodeId":"node-a","attempt":4,"generation":1}}`)
	if receipt.Status != "completed" || strings.Contains(receipt.Report, "assistant-model-secret") || !strings.Contains(receipt.Report, "[REDACTED]") || !reflect.DeepEqual(f.queryCalls, []string{"page:task-a", "logs:attempt_error"}) {
		t.Fatalf("receipt=%#v queries=%v", receipt, f.queryCalls)
	}
	if captured.Model != "platform-assistant-model" || captured.MaxOutputTokens != 8192 || captured.TurnID == f.tracker.CurrentLeaseForTest().Turn.ID || captured.TurnID != receipt.DelegationID || !strings.Contains(captured.TrustedContext, "user-a") || len(captured.History) != 0 {
		t.Fatalf("independent assistant request=%#v", captured)
	}
	detail, _ := f.service.GetConversation(t.Context(), "user-a", "workspace-a", f.request().ConversationID)
	var statuses []string
	for _, event := range detail.Events {
		if event.Type != workspaceagent.EventType(agentbotv1.PlatformAssistantDelegationEventType) {
			continue
		}
		var record agentbotv1.PlatformAssistantReceipt
		_ = json.Unmarshal(event.Data, &record)
		statuses = append(statuses, record.Status)
	}
	if !reflect.DeepEqual(statuses, []string{"running", "completed"}) {
		t.Fatalf("persisted lifecycle=%v", statuses)
	}
}

func TestPlatformAssistantGroupDelegationDeniedBeforeModel(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	request := f.request()
	turn := f.repository.Turns[request.TurnID]
	turn.Instructions = &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "group_context", Enabled: true}}}
	f.repository.Turns[request.TurnID] = turn
	models := &countingAssistantModels{}
	(*f.app.ModelsPtrForTest()) = models
	runs := 0
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		runs++
		return agentruntime.RuntimeResult{}, nil
	})
	if _, err := f.app.DelegatePlatformAssistant(t.Context(), f.principal, request); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("group delegation: %v", err)
	}
	if models.locks != 0 || runs != 0 {
		t.Fatalf("group delegation started model: locks=%d runs=%d", models.locks, runs)
	}
	tools, err := f.worker.PlatformAssistantToolsForTest(turn, func(context.Context, workspaceagent.Event) error { return nil })
	if err != nil || len(tools) != 0 {
		t.Fatalf("group delegation tools: %v, %v", tools, err)
	}
}

func TestPlatformAssistantFollowupUsesPersistedReportAcrossTurns(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	first := f.call(t, `{"question":"分析 task-a","target":{"kind":"task","id":"task-a"}}`)
	lease := f.tracker.CurrentLeaseForTest()
	_, _, err := f.repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "bot-summary", Role: "assistant", Text: "Bot 的转述不作为助手原始报告", ConversationID: lease.Turn.ConversationID, TurnID: lease.Turn.ID}})
	if err != nil {
		t.Fatal(err)
	}
	f.nextTurn(t, lease.Turn.ConversationID)
	var captured agentruntime.RuntimeRequest
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		captured = request
		return agentruntime.RuntimeResult{Text: "续接助手原始诊断"}, nil
	})
	second := f.call(t, `{"question":"继续查底层原因","delegationId":"`+first.DelegationID+`"}`)
	if second.ParentDelegationID != first.DelegationID || !reflect.DeepEqual(second.Target, first.Target) || len(captured.History) != 2 || captured.History[0].Text != first.Question || captured.History[1].Text != first.Report || strings.Contains(captured.History[1].Text, "Bot 的转述") {
		t.Fatalf("followup=%#v history=%#v", second, captured.History)
	}
	third := f.call(t, `{"question":"切换 task-b","delegationId":"`+second.DelegationID+`","target":{"kind":"task","id":"task-b"}}`)
	if third.Status != "failed" {
		t.Fatalf("cross-resource continuation accepted: %#v", third)
	}
}

func TestPlatformAssistantDelegationRejectsForeignAndInactiveContext(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	runtime := &sidecarRuntime{}
	f.app.SidecarForTest().Runtime = runtime
	for _, change := range []func(*identity.Principal, *workspaceagent.PlatformAssistantDelegationRequest){
		func(p *identity.Principal, _ *workspaceagent.PlatformAssistantDelegationRequest) {
			p.SubjectID = "user-b"
		},
		func(_ *identity.Principal, r *workspaceagent.PlatformAssistantDelegationRequest) {
			r.WorkspaceID = "workspace-b"
		},
		func(_ *identity.Principal, r *workspaceagent.PlatformAssistantDelegationRequest) {
			r.TurnID = "unknown"
		},
		func(_ *identity.Principal, r *workspaceagent.PlatformAssistantDelegationRequest) {
			r.ConversationID = "unknown"
		},
		func(_ *identity.Principal, r *workspaceagent.PlatformAssistantDelegationRequest) {
			r.Receipt.ParentDelegationID = "foreign-receipt"
		},
		func(_ *identity.Principal, r *workspaceagent.PlatformAssistantDelegationRequest) {
			r.Receipt.Question = ""
		},
	} {
		principal, request := f.principal, f.request()
		change(&principal, &request)
		if _, err := f.app.DelegatePlatformAssistant(t.Context(), principal, request); err == nil {
			t.Fatal("invalid context accepted")
		}
	}
	if runtime.request.TurnID != "" {
		t.Fatal("model started before context authorization")
	}
	f.principals.principal.WorkspaceIDs = nil
	if _, err := f.app.DelegatePlatformAssistant(t.Context(), f.principal, f.request()); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("revoked principal: %v", err)
	}
	var absent *workspaceagent.Application
	if _, err := absent.DelegatePlatformAssistant(t.Context(), f.principal, f.request()); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("absent assistant: %v", err)
	}
}

func TestPlatformAssistantEvidenceCallsFenceScopeAndPermissionChanges(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	request := f.request()
	tools, err := f.app.AssistantDelegationToolsForTest(identity.WithPrincipal(t.Context(), f.principal), f.principal, request, request.Receipt.Target)
	if err != nil {
		t.Fatal(err)
	}
	call := agentruntime.RuntimeToolCall{TurnID: request.Receipt.DelegationID, WorkspaceID: request.WorkspaceID, Name: workspaceagent.AssistantTaskLogsToolName + "__v1", Arguments: json.RawMessage(`{"taskId":"task-a","workNodeId":"node-a","source":"attempt_error","attempt":4,"generation":1}`)}
	tool := localTool(tools, call.Name)
	for _, input := range []string{
		`{"taskId":"task-b","workNodeId":"node-a","source":"attempt_error","attempt":4,"generation":1}`,
		`{"taskId":"task-a","workNodeId":"node-b","source":"attempt_error","attempt":4,"generation":1}`,
		`{"taskId":"task-a","workNodeId":"node-a","source":"attempt_error","attempt":3,"generation":1}`,
		`{"taskId":"task-a","workNodeId":"node-a","source":"attempt_error","attempt":4,"generation":2}`,
	} {
		invalid := call
		invalid.Arguments = json.RawMessage(input)
		if _, err := tool.Execute(t.Context(), invalid); err == nil {
			t.Fatal("query escaped pinned target")
		}
	}
	wrongTurn := call
	wrongTurn.TurnID = "another-turn"
	if _, err := tool.Execute(t.Context(), wrongTurn); err == nil {
		t.Fatal("query escaped delegated Turn")
	}
	if _, err := tool.Execute(t.Context(), call); err != nil || len(f.queryCalls) != 1 {
		t.Fatalf("authorized query: %v", err)
	}
	f.principals.principal.WorkspaceIDs = nil
	if _, err := tool.Execute(t.Context(), call); err == nil || len(f.queryCalls) != 1 {
		t.Fatal("query survived permission revocation")
	}
}

func TestPlatformAssistantCancellationAndFailureRemainExplicit(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	ctx, cancel := context.WithCancel(identity.WithPrincipal(t.Context(), f.principal))
	defer cancel()
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(ctx context.Context, _ agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		cancel()
		<-ctx.Done()
		return agentruntime.RuntimeResult{}, ctx.Err()
	})
	if _, err := f.app.DelegatePlatformAssistant(ctx, f.principal, f.request()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	f.app.SidecarForTest().Runtime = &sidecarRuntime{err: errors.New("unsafe backend detail: secret-token")}
	receipt := f.call(t, `{"question":"分析 task-a"}`)
	if receipt.Status != "failed" || strings.Contains(receipt.Report, "secret-token") {
		t.Fatalf("unsafe failure result=%#v", receipt)
	}
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		f.principals.principal.WorkspaceIDs = nil
		return agentruntime.RuntimeResult{Text: "不应返回已撤销权限的报告"}, nil
	})
	if _, err := f.app.DelegatePlatformAssistant(t.Context(), f.principal, f.request()); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("post-runtime authorization: %v", err)
	}
}
