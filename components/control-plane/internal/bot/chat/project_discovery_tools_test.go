package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type discoveryRepository struct {
	*localEventRepository
	project  api.Project
	lookup   api.ProjectLookupResult
	failure  error
	requests []api.Request
	contexts []context.Context
	response map[string]json.RawMessage
}

func (r *discoveryRepository) CallProject(ctx context.Context, user string, request api.Request) (json.RawMessage, error) {
	if r.failure != nil {
		return nil, r.failure
	}
	if user != r.project.UserID || request.WorkspaceID != r.project.WorkspaceID {
		return nil, workspaceagent.ErrForbidden
	}
	r.requests = append(r.requests, request)
	r.contexts = append(r.contexts, ctx)
	if raw, ok := r.response[request.Operation]; ok {
		return raw, nil
	}
	if request.Operation == "project.lookup" {
		return json.Marshal(r.lookup)
	}
	if request.Operation == "project.get" && request.ProjectID == r.project.ID {
		return json.Marshal(r.project)
	}
	return nil, workspaceagent.ErrNotFound
}

type discoveryWorkspace struct {
	fakeConversationWorkspace
	list conversationworkspace.RepositoryList
	err  error
	ctx  context.Context
}

func (w *discoveryWorkspace) ListProjectRepositories(ctx context.Context, _ iam.Principal, _, _ string) (conversationworkspace.RepositoryList, error) {
	w.ctx = ctx
	return w.list, w.err
}

type discoveryFixture struct {
	worker     *workspaceagent.Worker
	repo       *discoveryRepository
	principals *capabilityPrincipalResolver
	bridge     *localCapabilityBridge
	principal  iam.Principal
	run        native.RunRequest
	accepted   api.Accept
	workspace  *discoveryWorkspace
	lease      workspaceagent.Lease
}

func newDiscoveryFixture(t *testing.T) *discoveryFixture {
	t.Helper()
	return newDiscoveryFixtureWithRequest(t, workspaceagent.StartTurnRequest{PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
}

func newDiscoveryFixtureWithRequest(t *testing.T, request workspaceagent.StartTurnRequest) *discoveryFixture {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	request.WorkspaceID, request.UserID = "workspace-a", "user-a"
	request.Text, request.IdempotencyKey, request.Model = "common-tools 在哪里？", "discover", testModelLock
	accepted, err := service.StartTurn(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	var local api.Accept
	if err = workspaceagent.ConvertLocal(accepted, &local); err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	project := api.Project{ID: "project-a", Name: "common-tools", UserID: principal.SubjectID, WorkspaceID: "workspace-a", RootPath: "/workspace/projects/workspace-a/project-a", Instructions: "PRIVATE_INSTRUCTIONS", Revision: 1}
	identity := api.ProjectIdentity{ID: project.ID, Name: project.Name, WorkspaceID: project.WorkspaceID, RootPath: project.RootPath, Revision: 1}
	repo := &discoveryRepository{localEventRepository: &localEventRepository{Repository: repository}, project: project, lookup: api.ProjectLookupResult{Status: api.ProjectLookupMatched, Items: []api.ProjectIdentity{identity}, Total: 1}}
	workspace := &discoveryWorkspace{list: conversationworkspace.RepositoryList{Repositories: []conversationworkspace.Repository{{Name: "easy-filebeat", Path: "easy-filebeat", Branch: "main"}}}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: repo}), Workspace: workspace})
	principals := &capabilityPrincipalResolver{principal: principal}
	bridge := &localCapabilityBridge{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repo, Principals: principals, SessionCapabilities: bridge, ProjectTools: app}})
	return &discoveryFixture{worker: worker, repo: repo, principals: principals, bridge: bridge, principal: principal, run: native.RunRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}, accepted: local, workspace: workspace, lease: lease}
}

// 通过真实 MCP 和 LocalCapabilities 验证：未绑定项目也能先定位名称，再看到不同名仓库。
func TestUnboundNativeTurnCanDiscoverProjectAndRepositories(t *testing.T) {
	f := newDiscoveryFixture(t)
	_, prompt, closeBridge, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	if !strings.Contains(prompt, "project_lookup__v1") || f.accepted.Conversation.ProjectID != "" {
		t.Fatal("未绑定会话缺少项目发现工具提示")
	}
	session, err := platformmcp.NewSession(t.Context(), f.run.TurnID, f.run.WorkspaceID, f.bridge.tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	lookup, err := session.CallTool(t.Context(), "project_lookup__v1", json.RawMessage(`{"query":"common-tools"}`))
	if err != nil || !strings.Contains(string(lookup), f.repo.project.RootPath) || strings.Contains(string(lookup), "PRIVATE_INSTRUCTIONS") {
		t.Fatalf("lookup=%s, %v", lookup, err)
	}
	list, err := session.CallTool(t.Context(), "project_repositories__v1", json.RawMessage(`{"projectId":"project-a"}`))
	if err != nil || !strings.Contains(string(list), "repositories/easy-filebeat") || !strings.Contains(string(list), "common-tools") {
		t.Fatalf("repositories=%s, %v", list, err)
	}
	if f.accepted.Conversation.ProjectID != "" {
		t.Fatal("查询改变了会话绑定")
	}
}

func TestProjectDiscoveryFencesScopesRevocationAndSharedContext(t *testing.T) {
	f := newDiscoveryFixture(t)
	_, _, closeBridge, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	tool := localTool(f.bridge.tools, "project_lookup__v1")
	call := agentruntime.RuntimeToolCall{Name: "project_lookup__v1", WorkspaceID: f.run.WorkspaceID, TurnID: f.run.TurnID, Arguments: json.RawMessage(`{"query":"common-tools"}`)}
	for _, arguments := range []string{`{"workspaceId":"foreign"}`, `{"userId":"foreign"}`, `{"limit":21}`} {
		call.Arguments = json.RawMessage(arguments)
		if _, err = tool.Execute(t.Context(), call); err == nil {
			t.Fatalf("接受了越界参数 %s", arguments)
		}
	}
	call.Arguments = json.RawMessage(`{}`)
	call.TurnID = "foreign-turn"
	if _, err = tool.Execute(t.Context(), call); err == nil {
		t.Fatal("接受了其他 Turn")
	}
	call.TurnID = f.run.TurnID
	f.principals.principal.WorkspaceIDs = nil
	if _, err = tool.Execute(t.Context(), call); err == nil {
		t.Fatal("权限撤销后仍查询")
	}
	f.principals.principal = f.principal
	f.repo.failure = errors.New("runner unavailable")
	if _, err = tool.Execute(t.Context(), call); err == nil {
		t.Fatal("依赖故障被当作空列表")
	}
	f.repo.failure = nil
	f.accepted.Turn.PersonalMemorySnapshotID = workspaceagent.SharedContextSnapshotID
	f.bridge = &localCapabilityBridge{}
	f.worker.ConfigPtrForTest().SessionCapabilities = f.bridge
	_, prompt, closeShared, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeShared()
	if strings.Contains(prompt, "project_lookup") {
		t.Fatal("共享群上下文泄露个人项目工具")
	}
	for _, tool := range f.bridge.tools {
		if strings.HasPrefix(tool.Definition().Name, "project_") {
			t.Fatal("共享群上下文泄露个人项目工具")
		}
	}
}
