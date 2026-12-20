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
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectModelResolver struct{ workerModelResolver }

func (projectModelResolver) LockDefaultForRuntime(context.Context, string) (workspaceagent.ModelLock, error) {
	return testModelLock, nil
}

type projectTestRepository struct {
	*chattest.MemoryRepository
	calls    []api.Request
	memories []api.ProjectMemory
}

func (r *projectTestRepository) CallProject(_ context.Context, user string, q api.Request) (json.RawMessage, error) {
	if user != "user-a" || q.WorkspaceID != "workspace-a" || q.ProjectID != "project-a" {
		return nil, workspaceagent.ErrNotFound
	}
	r.calls = append(r.calls, q)
	switch q.Operation {
	case "project.get":
		return json.Marshal(api.Project{ID: q.ProjectID, UserID: user, WorkspaceID: q.WorkspaceID})
	case "project.memory.list", "project.memory.recall":
		if r.memories == nil {
			return json.RawMessage(`[]`), nil
		}
		return json.Marshal(r.memories)
	case "project.memory.upsert":
		var m api.ProjectMemory
		if json.Unmarshal(q.Value, &m) != nil {
			return nil, workspaceagent.ErrInvalid
		}
		r.memories = append(r.memories, m)
		return json.Marshal(m)
	}
	return nil, workspaceagent.ErrInvalid
}

type projectTestWorkspace struct {
	fakeConversationWorkspace
	project string
}

func (w *projectTestWorkspace) PrepareProject(_ context.Context, _ iam.Principal, ws, conv, project string) (conversationworkspace.Binding, error) {
	w.project = project
	w.prepareCalls++
	return conversationworkspace.Binding{WorkspaceID: ws, ConversationID: conv, Path: "/workspace/projects/" + ws + "/" + project, EnvironmentGeneration: 7}, nil
}

func TestApplicationProjectPrepareAndSendKeepImmutableBinding(t *testing.T) {
	for _, role := range []string{"", "discussion"} {
		t.Run("role="+role, func(t *testing.T) {
			repo := &projectTestRepository{MemoryRepository: chattest.NewMemoryRepository()}
			turns, _ := workspaceagent.New(repo)
			contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
			app, _ := workspaceagent.NewApplication(turns, contexts, projectModelResolver{workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}})
			ws := &projectTestWorkspace{}
			_ = app.SetConversationWorkspace(ws)
			_ = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
			principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
			input := workspaceagent.PrepareConversationRequest{ProjectRole: role, WorkspaceID: "workspace-a", ProjectID: "project-a", IdempotencyKey: "prepare", RuntimeID: "codex"}
			detail, err := app.PrepareConversation(t.Context(), principal, input)
			if err != nil || detail.Conversation.ProjectRole != role || detail.Conversation.ProjectID != "project-a" || ws.project != "project-a" {
				t.Fatalf("prepare %#v %v", detail, err)
			}
			input.ProjectID = "project-b"
			if _, err = app.PrepareConversation(t.Context(), principal, input); !errors.Is(err, workspaceagent.ErrConflict) {
				t.Fatalf("换项目重放=%v", err)
			}
			request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: detail.Conversation.ID, Text: "实现", IdempotencyKey: "send", ProjectID: "project-a"}
			accepted, err := app.SubmitTurn(t.Context(), principal, request)
			if err != nil || accepted.Conversation.ProjectRole != role || accepted.Conversation.ProjectID != "project-a" {
				t.Fatalf("send %#v %v", accepted, err)
			}
			if role == "discussion" {
				request.ProjectRole = "main"
				if _, err = app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
					t.Fatalf("replay role drift=%v", err)
				}
				request.IdempotencyKey = "role-drift"
				if _, err = app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrConflict) {
					t.Fatalf("bound role drift=%v", err)
				}
				request.IdempotencyKey = "send"
				request.ProjectRole = ""
			}
			request.ProjectID = "project-b"
			if _, err = app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
				t.Fatalf("幂等更换项目=%v", err)
			}
			request.IdempotencyKey = "another"
			if _, err = app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrConflict) {
				t.Fatalf("既有会话换项目=%v", err)
			}
			if _, err = app.ProjectOperation(t.Context(), iam.Principal{SubjectID: "user-a"}, api.Request{Operation: "project.list", WorkspaceID: "workspace-a"}); !errors.Is(err, workspaceagent.ErrForbidden) {
				t.Fatal("未授权项目查询")
			}
		})
	}
}

type projectCapabilityRepository struct {
	*localEventRepository
	project *projectTestRepository
}

func (r *projectCapabilityRepository) CallProject(ctx context.Context, user string, q api.Request) (json.RawMessage, error) {
	return r.project.CallProject(ctx, user, q)
}

// 验证工具在实际 LocalCapabilities 入口装配，且权限撤销阻止写记忆。
func TestLocalCapabilitiesProjectMemoryToolsFreezeScopeAndSource(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "实现功能", IdempotencyKey: "project-tools", PersonalMemorySnapshotID: "snapshot-a", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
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
	localAccepted.Conversation.ProjectID = "project-a"
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	principals := &capabilityPrincipalResolver{principal: principal}
	project := &projectTestRepository{MemoryRepository: repository}
	repo := &projectCapabilityRepository{localEventRepository: &localEventRepository{Repository: repository}, project: project}
	bridge := &localCapabilityBridge{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repo, Principals: principals, SessionCapabilities: bridge}})
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}
	_, prompt, close, err := worker.LocalCapabilities(t.Context(), principal, run, localAccepted)
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	if !strings.Contains(prompt, "project_memory_remember") {
		t.Fatal("缺少记忆使用提示")
	}
	tool := localTool(bridge.tools, "project_memory_remember__v1")
	call := agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "project_memory_remember__v1", Arguments: json.RawMessage(`{"title":"接口约定","content":"使用项目 ID 查询"}`)}
	if _, err = tool.Execute(t.Context(), call); err != nil {
		t.Fatal(err)
	}
	if len(project.calls) < 2 || project.calls[0].Operation != "project.memory.recall" || !strings.Contains(string(project.calls[0].Value), "exactTitle") {
		t.Fatal("记忆去重没有下推有界查询")
	}
	if len(project.memories) != 1 || project.memories[0].ProjectID != "project-a" || project.memories[0].SourceConversationID != run.ConversationID || project.memories[0].SourceTurnID != run.TurnID {
		t.Fatalf("来源=%#v", project.memories)
	}
	if _, err = tool.Execute(t.Context(), call); err != nil || len(project.memories) != 1 {
		t.Fatal("重复贡献产生重复记忆")
	}
	sharedBridge := &localCapabilityBridge{}
	worker.ConfigPtrForTest().SessionCapabilities = sharedBridge
	shared := localAccepted
	shared.Turn.PersonalMemorySnapshotID = workspaceagent.SharedContextSnapshotID
	_, sharedPrompt, closeShared, err := worker.LocalCapabilities(t.Context(), principal, run, shared)
	if err != nil {
		t.Fatal(err)
	}
	defer closeShared()
	for _, tool := range sharedBridge.tools {
		if tool.Definition().ProviderName() == "project_memory_remember__v1" {
			t.Fatal("群 Main 收到个人项目记忆工具")
		}
	}
	if strings.Contains(sharedPrompt, "project_memory_remember") {
		t.Fatal("群 Main 收到个人项目记忆工具")
	}
	principals.principal.WorkspaceIDs = nil
	call.Arguments = json.RawMessage(`{"title":"新记忆","content":"不应成功"}`)
	if _, err = tool.Execute(t.Context(), call); err == nil || len(project.memories) != 1 {
		t.Fatal("权限撤销后仍写记忆")
	}
}

// 新轮次重提炼相同内容也命中同一条记录，由 Store 的版本和墓碑规则拒绝复活。
func TestProjectMemoryRememberIdentitySurvivesTurnChange(t *testing.T) {
	repository := &projectTestRepository{}
	var ids []string
	for _, turn := range []string{"turn-a", "turn-b"} {
		repository.memories = nil
		tools, err := workspaceagent.ProjectMemoryTools(repository, "user-a", "workspace-a", "project-a", "conversation-a", turn)
		if err != nil {
			t.Fatal(err)
		}
		tool := localTool(tools, "project_memory_remember__v1")
		_, err = tool.Execute(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: "workspace-a", TurnID: turn, Name: "project_memory_remember__v1", Arguments: json.RawMessage(`{"title":"接口约定","content":"使用项目 ID 查询"}`)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, repository.memories[0].ID)
	}
	if ids[0] != ids[1] {
		t.Fatalf("跨轮次生成不同身份: %v", ids)
	}
}
