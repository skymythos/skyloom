package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadToolRepository struct {
	*chattest.MemoryRepository
	project        api.Project
	thread         api.Thread
	requests       []api.Request
	failure        error
	source         string
	response       map[string]json.RawMessage
	bindingFailure error
}

func (r *threadToolRepository) GetConversationBinding(ctx context.Context, user, id string) (workspaceagent.Conversation, error) {
	if r.bindingFailure != nil {
		return workspaceagent.Conversation{}, r.bindingFailure
	}
	return r.MemoryRepository.GetConversationBinding(ctx, user, id)
}

func (r *threadToolRepository) CallProject(ctx context.Context, user string, request api.Request) (json.RawMessage, error) {
	if r.failure != nil {
		return nil, r.failure
	}
	if user != r.project.UserID || request.WorkspaceID != r.project.WorkspaceID || request.ProjectID != r.project.ID {
		return nil, workspaceagent.ErrForbidden
	}
	r.requests = append(r.requests, request)
	if raw, ok := r.response[request.Operation]; ok {
		return raw, nil
	}
	switch request.Operation {
	case api.ProjectWorkRecallOperation:
		return fakeProjectWorkRecall(ctx, r, request)
	case "project.thread.lookup":
		return nil, workspaceagent.ErrNotFound
	case "project.get":
		return json.Marshal(r.project)
	case "project.thread.get":
		if request.ConversationID != r.thread.ID {
			return nil, workspaceagent.ErrNotFound
		}
		return json.Marshal(r.thread)
	case "project.thread.list":
		return json.Marshal([]api.Thread{r.thread})
	case "project.thread.create", "project.thread.review":
		return json.Marshal(r.thread)
	default:
		return nil, workspaceagent.ErrInvalid
	}
}

func (r *threadToolRepository) Accept(ctx context.Context, request workspaceagent.AcceptRequest) (workspaceagent.Acceptance, error) {
	r.source = workspaceagent.ThreadSourceTurnID(ctx)
	return r.MemoryRepository.Accept(ctx, request)
}

type threadToolFixture struct {
	app       *workspaceagent.Application
	repo      *threadToolRepository
	principal iam.Principal
	turn      workspaceagent.Turn
	models    *selectableApplicationModels
}

func newThreadToolFixture(t *testing.T, childRuntimes ...string) *threadToolFixture {
	t.Helper()
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	project := api.Project{ID: "project-a", WorkspaceID: "workspace-a", UserID: "user-a", Name: "项目", Instructions: "新项目规则", Revision: 4, MainConversationID: "main"}
	thread := api.Thread{ID: "thread-a", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, ParentConversationID: "main", Name: "shared-name", Title: "调查", State: api.ThreadActive, ReviewStatus: api.ThreadReviewPending, Revision: 1, Context: api.ProjectContext{Project: project}, Repositories: []api.ThreadRepository{}}
	thread.Context.Project.Instructions, thread.Context.Project.Revision = "冻结旧规则", 2
	repo := &threadToolRepository{MemoryRepository: chattest.NewMemoryRepository(), project: project, thread: thread, response: map[string]json.RawMessage{}}
	parent := workspaceagent.Conversation{ID: "main", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, UserID: principal.SubjectID, Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", ActionMode: workspaceagent.ActionModeAutomatic, ActionModeRevision: 1, AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7}
	if _, err := repo.PrepareConversation(t.Context(), parent); err != nil {
		t.Fatal(err)
	}
	child := parent
	child.ID, child.ThreadID, child.ParentConversationID = thread.ID, thread.ID, parent.ID
	if len(childRuntimes) > 0 {
		child.RuntimeID = childRuntimes[0]
	}
	if _, err := repo.PrepareConversation(t.Context(), child); err != nil {
		t.Fatal(err)
	}
	service, _ := workspaceagent.New(repo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	models := &selectableApplicationModels{}
	app, err := workspaceagent.NewApplication(service, contexts, models)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = app.SetInstructionResolver(&mutableInstructionResolver{content: "个人设置"})
	return &threadToolFixture{app: app, repo: repo, principal: principal, turn: workspaceagent.Turn{ID: "source-turn", ConversationID: parent.ID, WorkspaceID: project.WorkspaceID, UserID: principal.SubjectID, Model: testModelLock, WorkMode: workspaceagent.WorkModeDefault}, models: models}
}

func (f *threadToolFixture) call(t *testing.T, name, arguments, callID string) (json.RawMessage, error) {
	t.Helper()
	tools, _, err := f.app.ProjectThreadToolsForTest(t.Context(), f.principal, f.turn)
	if err != nil {
		return nil, err
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			return tool.Execute(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: f.turn.WorkspaceID, TurnID: f.turn.ID, Name: name, Arguments: json.RawMessage(arguments), SourceCallID: callID})
		}
	}
	return nil, workspaceagent.ErrCapabilityUnavailable
}

func TestProjectThreadCreateUsesFrozenMainScopeAndStableIdentity(t *testing.T) {
	f := newThreadToolFixture(t)
	for range 2 {
		if _, err := f.call(t, "project_thread_create__v1", `{"title":"调研","objective":"核对代码"}`, "create-1"); err != nil {
			t.Fatal(err)
		}
	}
	var creates []api.Request
	for _, request := range f.repo.requests {
		if request.Operation == "project.thread.create" {
			creates = append(creates, request)
		}
	}
	if len(creates) != 2 || creates[0].ConversationID != creates[1].ConversationID || creates[0].IdempotencyKey != creates[1].IdempotencyKey || !strings.HasPrefix(creates[0].ConversationID, "thread-") || creates[0].TurnID != f.turn.ID {
		t.Fatalf("unstable create: %+v", creates)
	}
	var input api.ThreadCreate
	_ = json.Unmarshal(creates[0].Value, &input)
	if input.ParentConversationID != "main" || len(input.Repositories) != 0 || input.Objective != "核对代码" {
		t.Fatalf("wrong create scope: %+v", input)
	}
	if _, err := f.call(t, "project_thread_create__v1", `{"title":"调研","objective":"核对代码","projectId":"foreign"}`, "create-2"); err == nil {
		t.Fatal("accepted foreign project")
	}
	if _, err := f.call(t, "project_thread_create__v1", `{"title":"调研","objective":"核对代码"}`, ""); err == nil {
		t.Fatal("created without stable provider call ID")
	}
}

func TestProjectThreadCreateUsesDiscoveredRepositoryScope(t *testing.T) {
	f := newThreadSyncFixture(t)
	first, second := f.repo.project.Repositories[0].Directory, f.repo.project.Repositories[1].Directory
	arguments := workspaceagent.DispatchPayloadForTest(map[string]any{"title": "调研", "objective": "核对代码", "repositories": []string{"repositories/" + first, "repositories/" + second}})
	if _, err := f.call(t, "project_thread_create__v1", string(arguments), "scoped-create"); err != nil {
		t.Fatal(err)
	}
	request := f.repo.requests[len(f.repo.requests)-1]
	var input api.ThreadCreate
	if json.Unmarshal(request.Value, &input) != nil || strings.Join(input.Repositories, ",") != first+","+second {
		t.Fatalf("checkout paths do not match Store association scope: %s", request.Value)
	}
	if len(f.bodies) != 2 {
		t.Fatalf("discovered checkout sync count=%d", len(f.bodies))
	}
	for _, directory := range []string{first, second} {
		if body := <-f.bodies; body["directory"] != directory {
			t.Fatalf("sync did not preserve full checkout path: %q want=%q", body["directory"], directory)
		}
	}
}

func TestProjectThreadSendUsesChildModelAndRecordsTrustedParentSource(t *testing.T) {
	f := newThreadToolFixture(t)
	f.repo.thread.ModelRef = &api.ThreadModelRef{GatewayID: "child-gateway", Model: "child-model"}
	first, err := f.call(t, "project_thread_send__v1", `{"threadId":"thread-a","text":"开始调查"}`, "send-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.call(t, "project_thread_send__v1", `{"threadId":"thread-a","text":"开始调查"}`, "send-1")
	if err != nil || string(first) != string(second) {
		t.Fatalf("retry=%s %s %v", first, second, err)
	}
	if f.repo.source != f.turn.ID || len(f.models.selected) != 1 || f.models.selected[0] != (workspaceagent.ModelRef{GatewayID: "child-gateway", Model: "child-model"}) {
		t.Fatalf("source/model: %q %+v", f.repo.source, f.models.selected)
	}
	detail, err := f.app.GetConversation(t.Context(), f.principal, "workspace-a", "thread-a")
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].WorkMode != f.turn.WorkMode {
		t.Fatalf("detail=%+v, %v", detail, err)
	}
	prompt := workspaceagent.InstructionPrompt(detail.Turns[0].Instructions)
	if !strings.Contains(prompt, "冻结旧规则") || strings.Contains(prompt, "新项目规则") {
		t.Fatal(prompt)
	}
}

func TestProjectThreadCommandsRejectPlanApprovalAndInactiveThreads(t *testing.T) {
	for _, mode := range []workspaceagent.WorkMode{workspaceagent.WorkModeDefault, workspaceagent.WorkModePlan} {
		t.Run(string(mode), func(t *testing.T) {
			f := newThreadToolFixture(t)
			f.turn.WorkMode = mode
			if mode == workspaceagent.WorkModeDefault {
				_, _ = f.repo.UpdateConversationActionMode(t.Context(), "user-a", "workspace-a", "main", workspaceagent.ActionModeConfirmEach, 1)
			}
			for _, name := range []string{"project_thread_create__v1", "project_thread_send__v1", "project_thread_review__v1"} {
				args := map[string]string{"project_thread_create__v1": `{"title":"a","objective":"b"}`, "project_thread_send__v1": `{"threadId":"thread-a","text":"b"}`, "project_thread_review__v1": `{"threadId":"thread-a","status":"accepted","note":"已验证","expectedRevision":1,"deliveryId":"delivery-one","deliveryDigest":"digest-one","requirementsRevision":1,"executionGeneration":1}`}
				if _, err := f.call(t, name, args[name], "deny"); err == nil {
					t.Fatalf("mutated in mode %s", mode)
				}
			}
			if _, err := f.call(t, "project_thread_list__v1", `{}`, "query"); err != nil {
				t.Fatal(err)
			}
		})
	}
	f := newThreadToolFixture(t)
	for _, state := range []api.ThreadState{api.ThreadCleaned, api.ThreadCleaning, api.ThreadFailed, api.ThreadPreparing} {
		f.repo.thread.State = state
		if _, err := f.call(t, "project_thread_send__v1", `{"threadId":"thread-a","text":"b"}`, "send"); err == nil {
			t.Fatalf("sent to %s", state)
		}
	}
}

func TestProjectThreadQueriesFenceOwnerProjectAndParent(t *testing.T) {
	f := newThreadToolFixture(t)
	if _, err := f.call(t, "project_thread_list__v1", `{}`, "list"); err != nil {
		t.Fatal(err)
	}
	f.repo.thread.ParentConversationID = "other-main"
	if _, err := f.call(t, "project_thread_list__v1", `{}`, "list"); err == nil {
		t.Fatal("listed another main's thread")
	}
	if _, err := f.call(t, "project_thread_get__v1", `{"threadId":"thread-a"}`, "get"); err == nil {
		t.Fatal("read another main's thread")
	}
	f.repo.thread.ParentConversationID, f.repo.thread.ProjectID = "main", "foreign-project"
	if _, err := f.call(t, "project_thread_send__v1", `{"threadId":"thread-a","text":"work"}`, "send"); err == nil {
		t.Fatal("sent across project")
	}
	f.repo.failure = errors.New("runner unavailable")
	if _, err := f.call(t, "project_thread_list__v1", `{}`, "list"); err == nil {
		t.Fatal("dependency failure became empty list")
	}
}

// 真实模型曾省略版本字段反复被Runner拒绝；工具目录必须事先声明完整审查合同。
func TestProjectThreadReviewToolRequiresCompleteEvidenceBinding(t *testing.T) {
	f := newThreadToolFixture(t)
	complete := map[string]any{"threadId": "thread-a", "status": "accepted", "note": "核对证据", "expectedRevision": 1, "deliveryId": "delivery-one", "deliveryDigest": "digest-one", "requirementsRevision": 1, "executionGeneration": 1}
	for _, field := range []string{"deliveryId", "deliveryDigest", "requirementsRevision", "executionGeneration"} {
		t.Run(field, func(t *testing.T) {
			input := map[string]any{}
			for key, value := range complete {
				if key != field {
					input[key] = value
				}
			}
			data, _ := json.Marshal(input)
			if _, err := f.call(t, "project_thread_review__v1", string(data), "missing-"+field); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
				t.Fatalf("missing %s reached review: %v", field, err)
			}
		})
	}
	for _, request := range f.repo.requests {
		if request.Operation == "project.thread.review" {
			t.Fatal("incomplete review reached Runner")
		}
	}
	data, _ := json.Marshal(complete)
	if _, err := f.call(t, "project_thread_review__v1", string(data), "complete"); err != nil {
		t.Fatal(err)
	}
	var review api.ThreadReview
	if err := json.Unmarshal(f.repo.requests[len(f.repo.requests)-1].Value, &review); err != nil {
		t.Fatal(err)
	}
	if review.DeliveryID != "delivery-one" || review.DeliveryDigest != "digest-one" || review.RequirementsRevision != 1 || review.ExecutionGeneration != 1 {
		t.Fatalf("lost review binding: %+v", review)
	}
}

func TestProjectThreadReviewOptionalNoteForAcceptedAndRequiredForRejected(t *testing.T) {
	f := newThreadToolFixture(t)
	acceptedNoNote := `{"threadId":"thread-a","status":"accepted","expectedRevision":1,"deliveryId":"delivery-one","deliveryDigest":"digest-one","requirementsRevision":1,"executionGeneration":1}`
	if _, err := f.call(t, "project_thread_review__v1", acceptedNoNote, "accepted-no-note"); err != nil {
		t.Fatalf("accepted review without note failed: %v", err)
	}
	for _, bad := range []struct{ id, body string }{
		{"rejected-no-note", `{"threadId":"thread-a","status":"rejected","expectedRevision":1,"deliveryId":"delivery-one","deliveryDigest":"digest-one","requirementsRevision":1,"executionGeneration":1}`},
		{"rejected-blank-note", `{"threadId":"thread-a","status":"rejected","note":"   ","expectedRevision":1,"deliveryId":"delivery-one","deliveryDigest":"digest-one","requirementsRevision":1,"executionGeneration":1}`},
	} {
		if _, err := f.call(t, "project_thread_review__v1", bad.body, bad.id); !errors.Is(err, agentruntime.ErrRuntimeToolInvalidArguments) {
			t.Fatalf("%s expected invalid arguments error, got %v", bad.id, err)
		}
	}
	rejectedWithNote := `{"threadId":"thread-a","status":"rejected","note":"请补充回归测试","expectedRevision":1,"deliveryId":"delivery-one","deliveryDigest":"digest-one","requirementsRevision":1,"executionGeneration":1}`
	if _, err := f.call(t, "project_thread_review__v1", rejectedWithNote, "rejected-with-note"); err != nil {
		t.Fatalf("rejected review with note failed: %v", err)
	}
}

func TestProjectThreadSendRejectsManagedWorkItemWithoutAnotherAcceptance(t *testing.T) {
	f := newThreadToolFixture(t)
	f.repo.thread.WorkItemID = "managed-work"
	f.repo.thread.OperationRevision = 1
	_, err := f.call(t, "project_thread_send__v1", `{"threadId":"thread-a","text":"开始已派发目标"}`, "bypass-dispatch")
	if err == nil {
		t.Fatal("managed dispatch was started through legacy send")
	}
	detail, err := f.repo.GetConversation(t.Context(), f.principal.SubjectID, f.turn.WorkspaceID, f.repo.thread.ID)
	if err != nil || len(detail.Turns) != 0 {
		t.Fatalf("bypass created another Turn: turns=%d err=%v", len(detail.Turns), err)
	}
}

func TestProjectThreadReviewToolBlocksAgentAcceptingCodeChanges(t *testing.T) {
	f := newThreadToolFixture(t)
	changed := true
	f.repo.thread.Repositories = []api.ThreadRepository{{Path: "app", Name: "app"}}
	f.repo.thread.Overview = &api.ThreadOverview{
		LatestDelivery: &api.DeliveryRevision{ID: "delivery-one", Digest: "digest-one", HasRepositoryChanges: &changed},
	}
	acceptBody := `{"threadId":"thread-a","status":"accepted","expectedRevision":1,"deliveryId":"delivery-one","deliveryDigest":"digest-one","requirementsRevision":1,"executionGeneration":1}`
	if _, err := f.call(t, "project_thread_review__v1", acceptBody, "agent-accept-code"); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("expected ErrRuntimeToolInvocation when agent accepts code changes, got %v", err)
	}
	for _, req := range f.repo.requests {
		if req.Operation == "project.thread.review" {
			t.Fatalf("blocked agent accept should not forward review request, got %+v", req)
		}
	}
	rejectBody := `{"threadId":"thread-a","status":"rejected","note":"请补单测","expectedRevision":1,"deliveryId":"delivery-one","deliveryDigest":"digest-one","requirementsRevision":1,"executionGeneration":1}`
	if _, err := f.call(t, "project_thread_review__v1", rejectBody, "agent-reject-code"); err != nil {
		t.Fatalf("expected agent reject to succeed, got %v", err)
	}
	var review api.ThreadReview
	if err := json.Unmarshal(f.repo.requests[len(f.repo.requests)-1].Value, &review); err != nil {
		t.Fatal(err)
	}
	if review.Source != "agent_tool" {
		t.Fatalf("expected review.Source=agent_tool, got %q", review.Source)
	}
}
