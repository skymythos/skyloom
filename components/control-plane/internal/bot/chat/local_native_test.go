package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type localCapabilityBridge struct {
	tools  []agentruntime.RuntimeTool
	opened [][]agentruntime.RuntimeTool
	scopes []string
	ctx    context.Context
}

type localEventRepository struct {
	workspaceagent.Repository
	events    []workspaceagent.Event
	mu        sync.Mutex
	questions map[string]userquestionv1.Question
}

func (r *localEventRepository) CreateUserQuestion(_ context.Context, user string, request userquestionv1.CreateRequest) (userquestionv1.Question, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.questions == nil {
		r.questions = map[string]userquestionv1.Question{}
	}
	if existing, ok := r.questions[request.QuestionID]; ok {
		return existing, nil
	}
	if request.ExpiresAt != nil {
		return userquestionv1.Question{}, errors.New("user question must not expire")
	}
	q := userquestionv1.Question{ID: request.QuestionID, UserID: user, WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, TurnID: request.TurnID, Message: request.Message, Schema: request.Schema, State: userquestionv1.StatePending, WaitState: userquestionv1.WaitWaiting, DeliveryState: userquestionv1.DeliveryPending, WaitOwnerInstance: request.WaitOwnerInstance, Revision: 1, CreatedAt: time.Now()}
	r.questions[q.ID] = q
	return q, nil
}
func (r *localEventRepository) ListUserQuestions(context.Context, string, string, string) ([]userquestionv1.Question, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]userquestionv1.Question, 0, len(r.questions))
	for _, q := range r.questions {
		out = append(out, q)
	}
	return out, nil
}
func (r *localEventRepository) GetUserQuestion(_ context.Context, _, _, _, id string) (userquestionv1.Question, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.questions[id], nil
}
func (r *localEventRepository) ReturnUserQuestion(_ context.Context, _ string, _, _ string, in userquestionv1.ReturnRequest) (userquestionv1.Question, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	q := r.questions[in.QuestionID]
	q.WaitState = userquestionv1.WaitReturned
	q.Revision++
	r.questions[q.ID] = q
	return q, nil
}
func (r *localEventRepository) InterruptUserQuestion(_ context.Context, _ string, _, _ string, in userquestionv1.InterruptRequest) (userquestionv1.Question, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	q := r.questions[in.QuestionID]
	q.WaitState = userquestionv1.WaitInterrupted
	q.WaitReason = in.Reason
	q.Revision++
	r.questions[q.ID] = q
	return q, nil
}
func (r *localEventRepository) HeartbeatUserQuestion(_ context.Context, _ string, _, _ string, in userquestionv1.HeartbeatRequest) (userquestionv1.Question, error) {
	return r.GetUserQuestion(context.Background(), "", "", "", in.QuestionID)
}

func (r *localEventRepository) AppendLocalEvent(_ context.Context, userID, workspaceID, conversationID, turnID string, event workspaceagent.Event) error {
	if userID != "user-a" || workspaceID != "workspace-a" || conversationID == "" || turnID == "" {
		return workspaceagent.ErrForbidden
	}
	event.TurnID = turnID
	r.events = append(r.events, event)
	return nil
}

func (r *localEventRepository) GetConversation(ctx context.Context, user, ws, conv string) (workspaceagent.ConversationDetail, error) {
	detail, err := r.Repository.GetConversation(ctx, user, ws, conv)
	detail.Events = append(detail.Events, r.events...)
	return detail, err
}

func (b *localCapabilityBridge) Open(ctx context.Context, _ iam.Principal, scope, _, _ string, tools []agentruntime.RuntimeTool) (native.MCPServer, func(), error) {
	b.tools, b.ctx = append(b.tools, tools...), ctx
	b.opened = append(b.opened, append([]agentruntime.RuntimeTool(nil), tools...))
	b.scopes = append(b.scopes, scope)
	return native.MCPServer{Name: "skymythos-platform"}, func() {}, nil
}

func TestLocalLarkCLIRechecksAcceptedTurnState(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "read Lark", IdempotencyKey: "local-lark-cli", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	running, _, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	resolver := &testCLILeaseResolver{}
	localEvents := &localEventRepository{Repository: repository}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: localEvents, Principals: &capabilityPrincipalResolver{principal: principal}, LarkCLI: resolver}})
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}
	initial := api.Accept{Turn: api.Turn{ID: accepted.Turn.ID, UserID: principal.SubjectID, WorkspaceID: run.WorkspaceID, ConversationID: run.ConversationID, Status: "queued"}}
	_, closeLease, err := worker.LocalLarkCLI(t.Context(), principal, run, initial)
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	if resolver.report == nil {
		t.Fatal("local CLI lease has no authorization reporter")
	}
	if err := resolver.report(t.Context(), missingLarkScope()); err != nil || len(localEvents.events) != 1 || localEvents.events[0].TurnID != run.TurnID {
		t.Fatalf("local CLI recovery was not routed to Runner: %v %+v", err, localEvents.events)
	}
	if err := resolver.authorize(t.Context()); err != nil {
		t.Fatalf("running accepted Turn rejected: %v", err)
	}
	if _, _, err := repository.Apply(t.Context(), running, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: running.Turn.Revision, FailureCode: "done", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.authorize(t.Context()); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("terminal Turn retained CLI access: %v", err)
	}
	initial.Turn.UserID = "other"
	if _, _, err := worker.LocalLarkCLI(t.Context(), principal, run, initial); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("wrong accepted Turn owner acquired CLI: %v", err)
	}
}

func TestLocalCapabilitiesAuthorizesDetachedLifetimeAndFencesExecution(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "diagnose", IdempotencyKey: "local-capabilities", PersonalMemorySnapshotID: "snapshot-a", PersonalMemorySnapshotSHA256: snapshotSHA256})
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
	executor := &recordingQueryExecutor{}
	registry, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{Definition: workspaceagent.QueryToolDefinition{Name: "get_task_status", Version: "v1", Description: "Read status.", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","properties":{"status":{"type":"string"}},"required":["status"]}`), Timeout: time.Second, MaxOutputBytes: 1024}, Executor: executor})
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: "get_task_status", Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	principals := &capabilityPrincipalResolver{principal: principal}
	bridge := &localCapabilityBridge{}
	events := &localEventRepository{Repository: repository}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: events, Principals: principals, QueryTools: registry, ToolAuthorizer: authorizer, SessionCapabilities: bridge}})
	// CallAgentConversation creates a detached lifetime without HTTP identity.
	lifetime, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}
	_, _, close, err := worker.LocalCapabilities(lifetime, principal, run, api.Accept{})
	if err != nil {
		t.Fatalf("new Agent turn capability preparation failed: %v", err)
	}
	defer close()
	if len(businessTools(t, bridge.tools)) != 2 {
		t.Fatalf("tools=%d", len(bridge.tools))
	}
	call := agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "get_task_status__v1", Arguments: json.RawMessage(`{}`)}
	if _, err = localTool(bridge.tools, call.Name).Execute(t.Context(), call); err != nil {
		t.Fatal(err)
	}
	principals.principal.WorkspaceIDs = nil
	if _, err = localTool(bridge.tools, call.Name).Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("revoked call=%v", err)
	}
	principals.principal = principal
	cancel()
	if bridge.ctx.Err() != context.Canceled {
		t.Fatal("capability lifetime lost cancellation")
	}
	if _, err = localTool(bridge.tools, call.Name).Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("canceled call=%v", err)
	}
	if len(executor.calls) != 1 {
		t.Fatalf("query executed %d times", len(executor.calls))
	}
	bridge.tools = nil
	if _, _, _, err = worker.LocalCapabilities(t.Context(), iam.Principal{SubjectID: "user-b"}, run, api.Accept{}); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) || bridge.tools != nil {
		t.Fatalf("unauthorized preparation=%v", err)
	}
}

func TestLocalNativeCapabilitiesReturnCurrentTurnCollaborationPrompt(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "coordinate", IdempotencyKey: "local-collaboration", PersonalMemorySnapshotID: "snapshot-a", PersonalMemorySnapshotSHA256: snapshotSHA256})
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
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
		Kind: agentruntime.RuntimeToolQuery, Name: "role_agent_members", Version: "v1", Description: "List confirmed members.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	bridge := &localCapabilityBridge{}
	events := &localEventRepository{Repository: repository}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: events, Principals: &capabilityPrincipalResolver{principal: principal}, SessionCapabilities: bridge, CollaborationTools: capabilityToolResolver{tools: tools, prompt: "LOCAL_CURRENT_TURN_COLLABORATION"}}})
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}
	servers, prompt, close, err := worker.LocalCapabilities(t.Context(), principal, run, api.Accept{})
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	if !strings.HasPrefix(prompt, workspaceagent.NativeBaseInstructions()) {
		t.Fatal("native runtime did not use the shared built-in base instructions")
	}
	if len(servers) != 2 || servers[0].Name != "skymythos-platform" || servers[1].Name != "skymythos-platform-interaction" || !containsAll(prompt, "LOCAL_CURRENT_TURN_COLLABORATION", workspaceagent.NativeAskUserTool, "等待结构化结果") || len(businessTools(t, bridge.tools)) != 2 || localTool(bridge.tools, "role_agent_members__v1").Definition().ProviderName() != "role_agent_members__v1" || localTool(bridge.tools, workspaceagent.NativeAskUserTool).Definition().ProviderName() != workspaceagent.NativeAskUserTool {
		t.Fatalf("local native collaboration injection: servers=%#v prompt=%q tools=%#v", servers, prompt, bridge.tools)
	}
	if len(bridge.opened) != 2 || len(bridge.opened[0]) != 1 || bridge.opened[0][0].Definition().ProviderName() != workspaceagent.NativeAskUserTool || len(businessTools(t, bridge.opened[1])) != 1 || localTool(bridge.opened[1], "role_agent_members__v1").Definition().ProviderName() != "role_agent_members__v1" || bridge.scopes[0] == bridge.scopes[1] {
		t.Fatalf("interaction MCP isolation: opened=%#v scopes=%#v", bridge.opened, bridge.scopes)
	}
}

func TestProjectLocalCollaborationReceiptHistoryPreservesStoreRoleAndProjectsReference(t *testing.T) {
	detail := workspaceagent.ConversationDetail{Messages: []workspaceagent.Message{
		{ID: "user-message", Role: "user", Text: "继续协调"},
		{ID: "receipt-message", Role: "system", Action: "collaboration_receipt", Text: "成员已完成审查"},
		{ID: "coordination-message", Role: "system", Action: "project_thread_coordination", Text: "Thread 内部协调记录"},
		{ID: "failure-message", Role: "system", Action: "project_thread_failed", Text: "Thread 执行失败"},
		{ID: "other-system-message", Role: "system", Action: "unrelated", Text: "不可投影"},
	}}
	projected := workspaceagent.ProjectLocalCollaborationReceiptHistory(detail)
	if detail.Messages[1].Role != "system" || detail.Messages[1].Text != "成员已完成审查" {
		t.Fatalf("projection mutated durable receipt: %#v", detail.Messages[1])
	}
	messages, err := workspaceagent.ContextMessages(projected, "", true)
	if err != nil || len(messages) != 3 || messages[1].Role != "assistant" || messages[1].Text != workspaceagent.CollaborationReceiptHistoryPrefix+"成员已完成审查" || messages[2].Role != "assistant" || messages[2].Text != workspaceagent.CollaborationReceiptHistoryPrefix+"Thread 内部协调记录" {
		t.Fatalf("projected history=%#v error=%v", messages, err)
	}
	if detail.Messages[2].Role != "system" || detail.Messages[2].Text != "Thread 内部协调记录" || projected.Messages[3].Role != "system" {
		t.Fatal("projection mutated coordination source or reclassified attention event")
	}
}

func TestLocalCapabilitiesAskUserPersistsQuestionAndFencesFurtherTools(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "need a choice", IdempotencyKey: "local-ask", PersonalMemorySnapshotID: "snapshot-a", PersonalMemorySnapshotSHA256: snapshotSHA256})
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
	executor := &recordingQueryExecutor{}
	registry, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{Definition: workspaceagent.QueryToolDefinition{Name: "get_task_status", Version: "v1", Description: "Read status.", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","properties":{"status":{"type":"string"}},"required":["status"]}`), Timeout: time.Second, MaxOutputBytes: 1024}, Executor: executor})
	if err != nil {
		t.Fatal(err)
	}
	authorizer, _ := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: "get_task_status", Version: "v1"})
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	events := &localEventRepository{Repository: repository}
	bridge := &localCapabilityBridge{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: events, Principals: &capabilityPrincipalResolver{principal: principal}, QueryTools: registry, ToolAuthorizer: authorizer, SessionCapabilities: bridge}})
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}
	_, prompt, close, err := worker.LocalCapabilities(t.Context(), principal, run, api.Accept{})
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	ask := localTool(bridge.tools, workspaceagent.NativeAskUserTool)
	result := make(chan json.RawMessage, 1)
	errs := make(chan error, 1)
	go func() {
		output, executeErr := ask.Execute(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: workspaceagent.NativeAskUserTool, SourceCallID: "rpc-1", Arguments: json.RawMessage(`{"message":"请选择发布环境","schema":{"type":"object","properties":{"environment":{"type":"string","enum":["staging","production"]}},"required":["environment"],"additionalProperties":false},"timeoutSeconds":10}`)})
		result <- output
		errs <- executeErr
	}()
	testChatPollUntil(t, time.Second, 10*time.Millisecond, func() bool {
		events.mu.Lock()
		n := len(events.questions)
		events.mu.Unlock()
		return n == 1
	}, func() {})
	status := localTool(bridge.tools, "get_task_status__v1")
	if _, err = status.Execute(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "get_task_status__v1", Arguments: json.RawMessage(`{}`)}); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || len(executor.calls) != 0 {
		t.Fatalf("tool after ask error=%v calls=%d", err, len(executor.calls))
	}
	events.mu.Lock()
	for id, q := range events.questions {
		q.State = userquestionv1.StateAnswered
		q.Answers = json.RawMessage(`{"environment":"staging"}`)
		q.Revision++
		events.questions[id] = q
	}
	events.mu.Unlock()
	output := <-result
	if executeErr := <-errs; executeErr != nil || !containsAll(string(output), `"action":"accept"`, `"environment":"staging"`) || !containsAll(prompt, workspaceagent.NativeAskUserTool, "回答后恢复") {
		t.Fatalf("ask output=%s err=%v prompt=%q", output, executeErr, prompt)
	}
	if _, err = status.Execute(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "get_task_status__v1", Arguments: json.RawMessage(`{}`)}); err != nil || len(executor.calls) != 1 {
		t.Fatalf("tool after answer error=%v calls=%d", err, len(executor.calls))
	}
}

func localTool(tools []agentruntime.RuntimeTool, name string) agentruntime.RuntimeTool {
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			return tool
		}
	}
	return agentruntime.RuntimeTool{}
}
