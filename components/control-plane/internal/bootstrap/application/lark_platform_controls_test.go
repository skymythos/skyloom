package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	questions "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type selectableControlModels struct{ stubWorkspaceModels }

type stubControlRoleAgents struct {
	state       collaboration.ConversationState
	discoverErr error
	discovered  []collaboration.AgentSummary
	dispatches  []collaboration.DirectDispatchRequest
	dispatchErr map[string]error
	cancelCalls []string
	cancelErr   map[string]error
	leaveCalls  int
	decisions   int
	pollCalls   []collaboration.InvocationRequest
	pollErr     error
}

func (stub *stubControlRoleAgents) List(context.Context, iam.Principal, string, string) (collaboration.ConversationState, error) {
	return stub.state, nil
}
func (stub *stubControlRoleAgents) Discover(context.Context, iam.Principal, string, string) ([]collaboration.AgentSummary, error) {
	return stub.discovered, stub.discoverErr
}
func (stub *stubControlRoleAgents) DispatchDirect(_ context.Context, _ iam.Principal, request collaboration.DirectDispatchRequest) (collaboration.DirectDispatchResult, error) {
	stub.dispatches = append(stub.dispatches, request)
	if err := stub.dispatchErr[request.AgentAssetID]; err != nil {
		return collaboration.DirectDispatchResult{}, err
	}
	return collaboration.DirectDispatchResult{Session: collaboration.Session{Agent: collaboration.AgentLock{DisplayName: request.AgentAssetID}}, Acceptance: agentconversationv1.DirectDispatchAcceptance{Turn: agentconversationv1.Turn{ID: "turn-" + request.AgentAssetID}}}, nil
}
func (stub *stubControlRoleAgents) CancelDirect(_ context.Context, _ iam.Principal, _, _, turnID string) error {
	stub.cancelCalls = append(stub.cancelCalls, turnID)
	return stub.cancelErr[turnID]
}
func (stub *stubControlRoleAgents) Decide(_ context.Context, _ iam.Principal, _ collaboration.DecisionRequest) (collaboration.Recommendation, *collaboration.Session, error) {
	stub.decisions++
	return collaboration.Recommendation{}, nil, nil
}
func (stub *stubControlRoleAgents) Leave(_ context.Context, _ iam.Principal, _ collaboration.LeaveRequest) (collaboration.Session, error) {
	stub.leaveCalls++
	return collaboration.Session{}, nil
}
func (stub *stubControlRoleAgents) Poll(_ context.Context, _ iam.Principal, request collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	stub.pollCalls = append(stub.pollCalls, request)
	return collaboration.InvocationResult{}, stub.pollErr
}

func (selectableControlModels) LockModel(_ context.Context, ref workspaceagent.ModelRef, runtimeID string) (workspaceagent.ModelLock, error) {
	if runtimeID != "codex" || ref.GatewayID != "gateway" || ref.Model != "chosen" && ref.Model != "second" {
		return workspaceagent.ModelLock{}, workspaceagent.ErrInvalid
	}
	return workspaceagent.ModelLock{GatewayID: ref.GatewayID, GatewayRevision: 1, CredentialRevision: 1, LogicalModel: ref.Model, ProviderID: "openai", ModelID: ref.Model, Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://example.test"}, nil
}

func (selectableControlModels) ListAvailableModels(_ context.Context, kind workspaceagent.ConversationType, runtimeID string) (workspaceagent.AvailableModels, error) {
	if kind != workspaceagent.ConversationTypeAgentSession || runtimeID != "codex" {
		return workspaceagent.AvailableModels{}, workspaceagent.ErrInvalid
	}
	return workspaceagent.AvailableModels{Models: []workspaceagent.AvailableModel{{ModelRef: workspaceagent.ModelRef{GatewayID: "gateway", Model: "chosen"}, DisplayName: "Chosen"}, {ModelRef: workspaceagent.ModelRef{GatewayID: "gateway", Model: "second"}, DisplayName: "Second"}}}, nil
}

func newControlWorkspaceApplication(t *testing.T) *workspaceagent.Application {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(stubPersonalMemory{})
	if err != nil {
		t.Fatal(err)
	}
	application, err := workspaceagent.NewApplication(service, contexts, selectableControlModels{})
	if err != nil {
		t.Fatal(err)
	}
	if err := application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}); err != nil {
		t.Fatal(err)
	}
	if err := application.SetConversationWorkspace(stubConversationWorkspace{}); err != nil {
		t.Fatal(err)
	}
	return application
}

func TestPlatformControlModelSelectionFreezesOnlyNextTurn(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	app := newControlWorkspaceApplication(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: app, Assistant: stubLarkPlatformAssistant{}, Now: time.Now}}
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0], Mode: larkModeFusionBot, TargetID: "assistant", RuntimeID: "codex", Revision: 4}
	actor := botchannel.Actor{UserID: principal.SubjectID}
	option := platformControlOptionID("gateway", "chosen")
	selected, err := backend.ProcessControl(t.Context(), actor, session, botchannel.ControlInput{Action: "control_model", ExpectedRevision: 4, Value: option})
	if err != nil || selected.Session.ModelRef == nil || selected.Session.ModelRef.Model != "chosen" || session.ModelRef != nil {
		t.Fatalf("model selection = %#v, err = %v", selected.Session.ModelRef, err)
	}
	accepted, err := backend.submitWorkspaceTurn(t.Context(), selected.Session, principal, botchannel.Input{Text: "check", IdempotencyKey: "control-model-next-turn"}, "")
	if err != nil || accepted.Execution == nil {
		t.Fatalf("submit selected model = %#v, err = %v", accepted.Execution, err)
	}
	detail, err := app.GetConversation(t.Context(), principal, session.WorkspaceID, accepted.Execution.ConversationID)
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Model.LogicalModel != "chosen" {
		t.Fatalf("frozen turn model = %#v, err = %v", detail.Turns, err)
	}
	nextSession := accepted.Session
	nextSession.Revision = 5
	changed, err := backend.ProcessControl(t.Context(), actor, nextSession, botchannel.ControlInput{Action: "control_model", ExpectedRevision: 5, Value: platformControlOptionID("gateway", "second")})
	if err != nil || changed.Session.ModelRef == nil || changed.Session.ModelRef.Model != "second" {
		t.Fatalf("switch while queued = %#v, err = %v", changed.Session.ModelRef, err)
	}
	detail, err = app.GetConversation(t.Context(), principal, session.WorkspaceID, accepted.Execution.ConversationID)
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Model.LogicalModel != "chosen" {
		t.Fatalf("first frozen turn changed after switch = %#v, err = %v", detail.Turns, err)
	}
	second, err := backend.submitWorkspaceTurn(t.Context(), changed.Session, principal, botchannel.Input{Text: "next", IdempotencyKey: "control-model-second-turn"}, "")
	if err != nil {
		t.Fatalf("submit next selected model: %v", err)
	}
	detail, err = app.GetConversation(t.Context(), principal, session.WorkspaceID, second.Execution.ConversationID)
	if err != nil || len(detail.Turns) != 2 || detail.Turns[0].Model.LogicalModel != "chosen" || detail.Turns[1].Model.LogicalModel != "second" {
		t.Fatalf("turn models after switch = %#v, err = %v", detail.Turns, err)
	}
}

func TestPlatformControlDispatchBatchPrevalidatesAndRetainsAcceptedTurns(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	roles := &stubControlRoleAgents{discovered: []collaboration.AgentSummary{
		{AssetID: "review", LatestVersion: "1.0", DisplayName: "审查", ExecutionKind: assetlibrary.AgentExecutionManagedRole},
		{AssetID: "build", LatestVersion: "1.0", DisplayName: "构建", ExecutionKind: assetlibrary.AgentExecutionManagedRole},
		{AssetID: "test", LatestVersion: "1.0", DisplayName: "测试", ExecutionKind: assetlibrary.AgentExecutionManagedRole},
	}, dispatchErr: map[string]error{"build": collaboration.ErrConflict}}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{RoleAgents: roles, Now: time.Now}}
	session := botchannel.Session{Mode: larkModeFusionBot, WorkspaceID: "workspace", ConversationID: "conversation"}
	options := []string{platformControlOptionID("review", "1.0"), platformControlOptionID("build", "1.0"), platformControlOptionID("test", "1.0")}
	input := botchannel.ControlInput{Text: "检查变更", IdempotencyKey: "callback-key", Values: append([]string(nil), options...)}
	input.Values[2] = platformControlOptionID("unknown", "1.0")
	if _, err := backend.dispatchControlAgent(t.Context(), principal, session, input); !errors.Is(err, conversation.ErrConflict) || len(roles.dispatches) != 0 {
		t.Fatalf("invalid selection caused writes: calls=%d err=%v", len(roles.dispatches), err)
	}
	input.Values[2] = options[2]
	result, err := backend.dispatchControlAgent(t.Context(), principal, session, input)
	if err != nil || result.Execution == nil || result.Execution.Kind != "workspace-turn-group" || len(result.Execution.Members) != 2 || result.Execution.Members[0].ID != "turn-review" || result.Execution.Members[1].ID != "turn-test" || !strings.Contains(result.Execution.Notice, "构建") {
		t.Fatalf("partial batch = %#v, err=%v", result, err)
	}
	if len(roles.dispatches) != 3 || roles.dispatches[0].IdempotencyKey == roles.dispatches[1].IdempotencyKey || roles.dispatches[1].IdempotencyKey == roles.dispatches[2].IdempotencyKey {
		t.Fatalf("member keys = %#v", roles.dispatches)
	}
	_, err = backend.dispatchControlAgent(t.Context(), principal, session, input)
	if err != nil || roles.dispatches[0].IdempotencyKey != roles.dispatches[3].IdempotencyKey || roles.dispatches[1].IdempotencyKey != roles.dispatches[4].IdempotencyKey {
		t.Fatalf("callback replay changed member keys: %#v err=%v", roles.dispatches, err)
	}
	roles.dispatchErr["build"] = errors.New("response lost")
	if _, err := backend.dispatchControlAgent(t.Context(), principal, session, input); err == nil || !strings.Contains(err.Error(), "response lost") {
		t.Fatalf("unknown outcome was finalized: %v", err)
	}
	if roles.dispatches[7].IdempotencyKey != roles.dispatches[1].IdempotencyKey {
		t.Fatalf("uncertain replay changed key: %#v", roles.dispatches)
	}
}

func TestPlatformControlBatchPollWaitsForEveryMemberAndNamesResults(t *testing.T) {
	t.Parallel()
	execution := botchannel.Execution{Kind: "workspace-turn-group", WorkspaceID: "workspace", ConversationID: "conversation", Notice: "未接纳：构建。", Members: []botchannel.Execution{
		{Kind: "workspace-turn", ID: "review", WorkspaceID: "workspace", ConversationID: "conversation", Name: "审查"},
		{Kind: "workspace-turn", ID: "test", WorkspaceID: "workspace", ConversationID: "conversation", Name: "测试"},
	}}
	progress, err := aggregatePlatformMemberTurns(t.Context(), execution, func(_ context.Context, member botchannel.Execution) (botchannel.PollResult, error) {
		if member.ID == "review" {
			return botchannel.PollResult{Done: true, Text: "已完成"}, nil
		}
		return botchannel.PollResult{Text: "执行中…"}, nil
	})
	if err != nil || progress.Done || !strings.Contains(progress.Text, "审查：已完成") || !strings.Contains(progress.Text, "测试：执行中") || !strings.Contains(progress.Text, execution.Notice) {
		t.Fatalf("batch progress = %#v err=%v", progress, err)
	}
	done, err := aggregatePlatformMemberTurns(t.Context(), execution, func(_ context.Context, member botchannel.Execution) (botchannel.PollResult, error) {
		return botchannel.PollResult{Done: true, Text: "已完成"}, nil
	})
	if err != nil || !done.Done || !strings.Contains(done.Text, "审查：已完成") || !strings.Contains(done.Text, "测试：已完成") {
		t.Fatalf("batch done = %#v err=%v", done, err)
	}
	execution.Members[1].ConversationID = "foreign"
	if _, err := aggregatePlatformMemberTurns(t.Context(), execution, func(context.Context, botchannel.Execution) (botchannel.PollResult, error) {
		return botchannel.PollResult{}, nil
	}); !errors.Is(err, conversation.ErrConflict) {
		t.Fatalf("foreign turn accepted: %v", err)
	}
}

func TestPlatformControlBatchProjectsOnlyItsQuestionsIncludingTerminal(t *testing.T) {
	t.Parallel()
	items := []questions.Question{
		{ID: "pending", ParentTurnID: "turn-a", MemberID: "member-a", State: questions.StatePending},
		{ID: "answered", ParentTurnID: "turn-b", MemberID: "member-b", State: questions.StateAnswered},
		{ID: "unrelated", ParentTurnID: "other", State: questions.StatePending},
	}
	views := projectGroupPlatformQuestions(items, []imgateway.AgentMemberView{{ID: "member-a", Name: "审查"}, {ID: "member-b", Name: "测试"}}, []botchannel.Execution{{ID: "turn-a"}, {ID: "turn-b"}})
	if len(views) != 2 || views[0].ID != "pending" || views[0].TurnID != "turn-a" || views[1].ID != "answered" || views[1].TurnID != "turn-b" || views[1].State != questions.StateAnswered {
		t.Fatalf("batch question projection = %#v", views)
	}
}

func TestPlatformControlBatchRetryDoesNotSubmitMainAgentTurn(t *testing.T) {
	t.Parallel()
	backend := &larkPlatformBackend{}
	session := botchannel.Session{LastExecution: &botchannel.Execution{Kind: "workspace-turn-group", ID: "batch"}}
	result, err := backend.retry(t.Context(), session, iam.Principal{}, "retry-key")
	if err != nil || result.Execution != nil || !strings.Contains(result.Text, "重新选择") {
		t.Fatalf("batch retry = %#v err=%v", result, err)
	}
}

func TestPlatformControlBatchCancelRequestsEveryRunningMember(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	app := newControlWorkspaceApplication(t)
	prepared, err := app.PrepareConversation(t.Context(), principal, workspaceagent.PrepareConversationRequest{WorkspaceID: "workspace", RuntimeID: "codex", IdempotencyKey: "prepare-cancel"})
	if err != nil {
		t.Fatal(err)
	}
	turns := make([]botchannel.Execution, 0, 2)
	for index, name := range []string{"审查", "测试"} {
		accepted, err := app.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace", ConversationID: prepared.Conversation.ID, ConversationType: workspaceagent.ConversationTypeAgentSession, Text: name, ModelRef: &workspaceagent.ModelRef{GatewayID: "gateway", Model: "chosen"}, IdempotencyKey: fmt.Sprintf("turn-%d", index)})
		if err != nil {
			t.Fatal(err)
		}
		turns = append(turns, botchannel.Execution{Kind: "workspace-turn", ID: accepted.Turn.ID, WorkspaceID: "workspace", ConversationID: prepared.Conversation.ID, Name: name})
	}
	roles := &stubControlRoleAgents{cancelErr: map[string]error{turns[1].ID: collaboration.ErrExecutionUnavailable}}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{WorkspaceAgent: app, RoleAgents: roles}}
	session := botchannel.Session{WorkspaceID: "workspace", ConversationID: prepared.Conversation.ID, LastExecution: &botchannel.Execution{Kind: "workspace-turn-group", WorkspaceID: "workspace", ConversationID: prepared.Conversation.ID, Members: turns}}
	result, err := backend.cancel(t.Context(), session, principal)
	if err != nil || len(roles.cancelCalls) != 2 || roles.cancelCalls[0] != turns[0].ID || roles.cancelCalls[1] != turns[1].ID || !strings.Contains(result.Text, "未能确认取消") {
		t.Fatalf("batch cancellation = %#v calls=%#v err=%v", result, roles.cancelCalls, err)
	}
	detail, err := app.GetConversation(t.Context(), principal, "workspace", prepared.Conversation.ID)
	if err != nil || detail.Turns[0].Status != workspaceagent.TurnQueued || detail.Turns[1].Status != workspaceagent.TurnQueued {
		t.Fatalf("cancel request changed durable Turn before member settled: %#v err=%v", detail.Turns, err)
	}
}

func TestPlatformControlSeparatesConfigurationAndQuestionRevisions(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{}}}
	session := botchannel.Session{UserID: principal.SubjectID, Mode: larkModeFusionBot, Revision: 8}
	actor := botchannel.Actor{UserID: principal.SubjectID}
	if _, err := backend.ProcessControl(t.Context(), actor, session, botchannel.ControlInput{Action: "control_refresh", ExpectedRevision: 7}); !errors.Is(err, conversation.ErrConflict) {
		t.Fatalf("stale control action error = %v", err)
	}
	// Question 的版本属于持久问题；控制卡配置变化不能先把它判为过期。
	if _, err := backend.ProcessControl(t.Context(), actor, session, botchannel.ControlInput{Action: "question_answer", ExpectedRevision: 7}); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("question reached its own validation, err = %v", err)
	}
}

func TestPlatformControlOptionIdentityAndMemberQuestionProjection(t *testing.T) {
	t.Parallel()
	first, second := "asset/with:separator", "1.2.3"
	id := platformControlOptionID(first, second)
	gotFirst, gotSecond, ok := parsePlatformControlOptionID(id)
	if !ok || gotFirst != first || gotSecond != second {
		t.Fatalf("decoded option = %q %q %t", gotFirst, gotSecond, ok)
	}
	if _, _, ok := parsePlatformControlOptionID("invalid"); ok {
		t.Fatal("invalid option accepted")
	}
	views := projectPlatformQuestions([]questions.Question{{ID: "q-1", TurnID: "member-child", ParentTurnID: "direct-parent", MemberID: "member-1", Message: "继续吗？", State: questions.StatePending, Revision: 2}}, []imgateway.AgentMemberView{{ID: "member-1", Name: "审查员"}}, "direct-parent")
	if len(views) != 1 || views[0].TurnID != "direct-parent" || views[0].Agent != "审查员" || views[0].Revision != 2 {
		t.Fatalf("member question = %#v", views)
	}
}

func TestPlatformControlMemberCASReplayUsesPersistedTerminalState(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	member := collaboration.Session{ID: "member-1", Status: collaboration.SessionLeft, Revision: 2, Agent: collaboration.AgentLock{DisplayName: "审查员"}}
	recommendation := collaboration.Recommendation{ID: "recommendation-1", Status: collaboration.RecommendationConfirmed, Revision: 2, Agent: collaboration.AgentLock{DisplayName: "架构师"}}
	roles := &stubControlRoleAgents{state: collaboration.ConversationState{Sessions: []collaboration.Session{member}, Recommendations: []collaboration.Recommendation{recommendation}}}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, RoleAgents: roles, Assistant: stubLarkPlatformAssistant{}}}
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0], ConversationID: "conversation-1", Mode: larkModeFusionBot, Revision: 4}
	actor := botchannel.Actor{UserID: principal.SubjectID}
	for _, action := range []botchannel.ControlInput{{Action: "control_agent_leave", Value: member.ID, MemberRevision: 1, ExpectedRevision: 4}, {Action: "control_agent_accept", Value: recommendation.ID, MemberRevision: 1, ExpectedRevision: 4}} {
		if _, err := backend.ProcessControl(t.Context(), actor, session, action); err != nil {
			t.Fatalf("replay %s: %v", action.Action, err)
		}
	}
	if roles.leaveCalls != 0 || roles.decisions != 0 {
		t.Fatalf("terminal replay issued writes: leave=%d decide=%d", roles.leaveCalls, roles.decisions)
	}
	if _, err := backend.ProcessControl(t.Context(), actor, session, botchannel.ControlInput{Action: "control_agent_reject", Value: recommendation.ID, MemberRevision: 1, ExpectedRevision: 4}); !errors.Is(err, conversation.ErrConflict) {
		t.Fatalf("opposite decision replay error = %v", err)
	}
}

func TestPlatformControlValidatesQuestionFormBeforeEnqueue(t *testing.T) {
	t.Parallel()
	backend := &larkPlatformBackend{}
	schema := json.RawMessage(`{"type":"object","properties":{"count":{"type":"integer","minimum":1}},"required":["count"]}`)
	if err := backend.ValidateQuestionAnswer(schema, json.RawMessage(`{"count":"3"}`)); err != nil {
		t.Fatalf("valid form rejected: %v", err)
	}
	if err := backend.ValidateQuestionAnswer(schema, json.RawMessage(`{"count":"bad"}`)); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("invalid form accepted: %v", err)
	}
}

func TestPlatformControlCatalogFailureKeepsAuthorizedProjection(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, RoleAgents: &stubControlRoleAgents{discoverErr: errors.New("catalog offline")}, Assistant: stubLarkPlatformAssistant{},
	}}
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0], Mode: larkModeFusionBot, Revision: 3}
	views, err := backend.ProjectConversation(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, nil)
	if err != nil || views.Control == nil || views.Control.Revision != 3 || views.Control.Notice == "" {
		t.Fatalf("degraded projection = %#v, err = %v", views, err)
	}
	backend.RoleAgents = &stubControlRoleAgents{discoverErr: collaboration.ErrForbidden}
	if _, err = backend.ProjectConversation(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, nil); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("forbidden catalog did not fail closed: %v", err)
	}
}

func TestPlatformControlPollsOnlyExactMemberInvocation(t *testing.T) {
	t.Parallel()
	roles := &stubControlRoleAgents{state: collaboration.ConversationState{Sessions: []collaboration.Session{{ID: "member-a", Status: collaboration.SessionWorking, LastInvocationID: "invocation-a", LastInvocationTurnID: "turn-a"}}}}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{RoleAgents: roles}}
	principal := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	execution := botchannel.Execution{Kind: "workspace-turn", ID: "turn-a", WorkspaceID: "workspace", ConversationID: "conversation"}
	mainTurn := workspaceagent.ConversationDetail{Messages: []workspaceagent.Message{{TurnID: "turn-a", Role: "user", Text: "main input"}}}
	advanced, err := backend.advancePlatformRoleTurn(t.Context(), principal, execution, mainTurn)
	if err != nil || advanced || len(roles.pollCalls) != 0 {
		t.Fatalf("main turn polled member: advanced=%t calls=%d err=%v", advanced, len(roles.pollCalls), err)
	}
	memberTurn := workspaceagent.ConversationDetail{Messages: []workspaceagent.Message{{TurnID: "turn-a", Role: "user", Recipient: &workspaceagent.MessageAgent{Kind: "role_agent", SessionID: "member-a"}}}}
	advanced, err = backend.advancePlatformRoleTurn(t.Context(), principal, execution, memberTurn)
	if err != nil || !advanced || len(roles.pollCalls) != 1 || roles.pollCalls[0].InvocationID != "invocation-a" || roles.pollCalls[0].SessionID != "member-a" || roles.pollCalls[0].TurnID != "turn-a" {
		t.Fatalf("exact member poll: advanced=%t calls=%#v err=%v", advanced, roles.pollCalls, err)
	}
	roles.pollErr = collaboration.ErrExecutionUnavailable
	advanced, err = backend.advancePlatformRoleTurn(t.Context(), principal, execution, memberTurn)
	if err != nil || advanced || len(roles.pollCalls) != 2 {
		t.Fatalf("transient poll: advanced=%t calls=%d err=%v", advanced, len(roles.pollCalls), err)
	}
	roles.state.Sessions[0].LastInvocationTurnID = "other-turn"
	advanced, err = backend.advancePlatformRoleTurn(t.Context(), principal, execution, memberTurn)
	if !errors.Is(err, conversation.ErrConflict) || advanced || len(roles.pollCalls) != 2 {
		t.Fatalf("foreign invocation was polled: advanced=%t calls=%d err=%v", advanced, len(roles.pollCalls), err)
	}
}

func TestPlatformControlRestoresPendingQuestionsWithoutLastExecution(t *testing.T) {
	t.Parallel()
	items := []questions.Question{
		{ID: "member-question", TurnID: "member-child", ParentTurnID: "direct-parent", MemberID: "member-a", State: questions.StatePending, Revision: 3},
		{ID: "main-question", TurnID: "main-turn", State: questions.StatePending, Revision: 4},
		{ID: "old-answer", TurnID: "old-turn", State: questions.StateAnswered, Revision: 5},
	}
	views := projectPendingPlatformQuestions(items, []imgateway.AgentMemberView{{ID: "member-a", Name: "审查员"}})
	if len(views) != 2 || views[0].TurnID != "direct-parent" || views[0].Agent != "审查员" || views[1].TurnID != "main-turn" {
		t.Fatalf("restored pending questions = %#v", views)
	}
}
