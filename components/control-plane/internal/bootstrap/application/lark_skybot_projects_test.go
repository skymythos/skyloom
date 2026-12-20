package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type skyBotProjectsRepository struct {
	*chattest.MemoryRepository
	projects             []api.Project
	calls                []api.Request
	failOperation        string
	failure              error
	conflictWinner       string
	cloudOnly            bool
	rejectedConversation string
	acceptedTargets      []string
}

func (r *skyBotProjectsRepository) Accept(ctx context.Context, request workspaceagent.AcceptRequest) (workspaceagent.Acceptance, error) {
	r.acceptedTargets = append(r.acceptedTargets, request.Conversation.ID)
	if request.Conversation.ID == r.rejectedConversation {
		return workspaceagent.Acceptance{}, workspaceagent.ErrConflict
	}
	return r.MemoryRepository.Accept(ctx, request)
}

func (r *skyBotProjectsRepository) CallProject(ctx context.Context, user string, request api.Request) (json.RawMessage, error) {
	machine, explicit := executionenvironment.Selected(ctx)
	if r.cloudOnly && (!explicit || machine != "") {
		return nil, errors.New("project operation requires explicit cloud context")
	}
	r.calls = append(r.calls, request)
	if request.Operation == r.failOperation {
		return nil, r.failure
	}
	if request.Operation == "project.list" {
		return json.Marshal(r.projects)
	}
	for i := range r.projects {
		project := &r.projects[i]
		if project.ID != request.ProjectID || project.UserID != user || project.WorkspaceID != request.WorkspaceID {
			continue
		}
		switch request.Operation {
		case "project.get":
			return json.Marshal(project)
		case "project.main.bind":
			if r.conflictWinner != "" {
				project.MainConversationID = r.conflictWinner
				return nil, workspaceagent.ErrConflict
			}
			var value struct {
				ConversationID string `json:"conversationId"`
			}
			if err := json.Unmarshal(request.Value, &value); err != nil {
				return nil, err
			}
			if project.MainConversationID != "" && project.MainConversationID != value.ConversationID {
				return nil, workspaceagent.ErrConflict
			}
			project.MainConversationID = value.ConversationID
			return json.Marshal(project)
		case "project.memory.list", "project.memory.recall":
			return json.RawMessage(`[]`), nil
		case "project.thread.get":
			return json.Marshal(api.Thread{ID: request.ConversationID, WorkspaceID: project.WorkspaceID, ProjectID: project.ID,
				ParentConversationID: project.MainConversationID, Context: api.ProjectContext{Project: *project}})
		}
	}
	return nil, workspaceagent.ErrNotFound
}

type skyBotProjectWorkspace struct{ stubConversationWorkspace }

func (skyBotProjectWorkspace) PrepareProject(_ context.Context, _ iam.Principal, workspace, id, _ string) (conversationworkspace.Binding, error) {
	return conversationworkspace.Binding{WorkspaceID: workspace, ConversationID: id, Path: "/workspace/project", EnvironmentGeneration: 1}, nil
}

func newSkyBotProjectsFixture(t *testing.T) (*larkPlatformBackend, *skyBotProjectsRepository, iam.Principal, botchannel.Session) {
	t.Helper()
	principal := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}}
	repository := &skyBotProjectsRepository{MemoryRepository: chattest.NewMemoryRepository(), cloudOnly: true,
		projects: []api.Project{{ID: "project", UserID: "owner", WorkspaceID: "workspace", Name: "真实项目"}}}
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(stubPersonalMemory{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(service, contexts, stubWorkspaceModels{})
	if err != nil {
		t.Fatal(err)
	}
	if err = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}); err != nil {
		t.Fatal(err)
	}
	if err = app.SetConversationWorkspace(skyBotProjectWorkspace{}); err != nil {
		t.Fatal(err)
	}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{WorkspaceAgent: app, Projects: app, Now: time.Now}}
	return backend, repository, principal, botchannel.Session{UserID: "owner", WorkspaceID: "workspace", Mode: larkModeAssistant}
}

func seedSkyBotProjectConversation(t *testing.T, repository *skyBotProjectsRepository, id string, mutate func(*workspaceagent.Conversation)) {
	t.Helper()
	value := workspaceagent.Conversation{ID: id, UserID: "owner", WorkspaceID: "workspace", ProjectID: "project", Type: workspaceagent.ConversationTypeAgentSession,
		RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, EnvironmentGeneration: 1, CreatedAt: time.Unix(1, 0)}
	if mutate != nil {
		mutate(&value)
	}
	if _, err := repository.PrepareConversation(t.Context(), value); err != nil {
		t.Fatal(err)
	}
}

func TestLarkSkyBotProjectsListsRunnerProjectsAndSelectionCreatesNothing(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	repository.projects = append(repository.projects, api.Project{ID: "archived", UserID: "owner", WorkspaceID: "workspace", Name: "归档项目", Archived: true})
	session.WorkspaceID = ""
	ctx := executionenvironment.WithMachine(t.Context(), "other-machine")
	listed, err := backend.selectProject(ctx, session, principal, nil)
	if err != nil || !strings.Contains(listed.Text, "真实项目") || strings.Contains(listed.Text, "归档项目") || listed.Session.WorkspaceID != "workspace" {
		t.Fatalf("list = %#v, %v", listed, err)
	}
	selected, err := backend.selectProject(ctx, listed.Session, principal, []string{"project"})
	if err != nil || selected.Session.Mode != larkModeFusionBot || selected.Session.ProjectID != "project" || selected.Session.ConversationID != "" {
		t.Fatalf("select = %#v, %v", selected, err)
	}
	conversations, err := backend.WorkspaceAgent.ListConversations(t.Context(), principal, "workspace", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(conversations) != 0 {
		t.Fatalf("selection created conversations: %#v, %v", conversations, err)
	}
	archived, err := backend.selectProject(ctx, listed.Session, principal, []string{"archived"})
	if err != nil || archived.Session.ProjectID != "" {
		t.Fatalf("archived selected = %#v, %v", archived, err)
	}
}

func TestLarkSkyBotProjectsRejectsForeignScope(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"owner", "workspace", "workspace-access"} {
		t.Run(field, func(t *testing.T) {
			backend, repository, principal, session := newSkyBotProjectsFixture(t)
			switch field {
			case "owner":
				repository.projects[0].UserID = "other"
			case "workspace":
				repository.projects[0].WorkspaceID = "other"
			case "workspace-access":
				session.WorkspaceID = "other"
			}
			if _, err := backend.selectProject(t.Context(), session, principal, nil); !errors.Is(err, workspaceagent.ErrForbidden) {
				t.Fatalf("foreign scope = %v", err)
			}
		})
	}
}

func TestLarkSkyBotProjectSelectionRestoresMainAndClearsPreviousContext(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	seedSkyBotProjectConversation(t, repository, "main", nil)
	repository.projects[0].MainConversationID = "main"
	session.ConversationID, session.RuntimeID, session.MachineID, session.EnvironmentID = "old", "claude", "local", "environment"
	session.History = []botchannel.Message{{Role: "user", Text: "old"}}
	session.Skills = []botchannel.Skill{{ID: "old"}}
	session.LastExecution = &botchannel.Execution{ID: "old"}
	session.ModelRef = &imgateway.ModelRef{GatewayID: "old"}
	selected, err := backend.selectProject(t.Context(), session, principal, []string{"project"})
	if err != nil {
		t.Fatal(err)
	}
	value := selected.Session
	if value.ConversationID != "main" || value.RuntimeID != "codex" || value.MachineID != "" || value.EnvironmentID != "" || len(value.History) != 0 || len(value.Skills) != 0 || value.ModelRef != nil || value.LastExecution != nil {
		t.Fatalf("restored = %#v", value)
	}
	newResult, err := backend.newConversation(value)
	if err != nil || newResult.Session.ConversationID != "main" || strings.Contains(newResult.Text, "/skybot") || !strings.Contains(newResult.Text, "/dev-machine") {
		t.Fatalf("new replaced main = %#v, %v", newResult, err)
	}
}

func TestLarkSkyBotProjectRejectsDiscussionOrChildMain(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"discussion", "thread", "parent", "owner", "workspace", "project", "machine"} {
		t.Run(field, func(t *testing.T) {
			backend, repository, principal, session := newSkyBotProjectsFixture(t)
			seedSkyBotProjectConversation(t, repository, "invalid", func(value *workspaceagent.Conversation) {
				switch field {
				case "discussion":
					value.ProjectRole = "discussion"
				case "thread":
					value.ThreadID = "child"
				case "parent":
					value.ParentConversationID = "parent"
				case "owner":
					value.UserID = "other"
				case "workspace":
					value.WorkspaceID = "other"
				case "project":
					value.ProjectID = "other"
				case "machine":
					value.MachineID = "local"
				}
			})
			repository.projects[0].MainConversationID = "invalid"
			if _, err := backend.selectProject(t.Context(), session, principal, []string{"project"}); err == nil {
				t.Fatal("invalid main accepted")
			}
		})
	}
}

func TestLarkSkyBotProjectFirstSendPreparationIsIdempotent(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	selected, err := backend.selectProject(t.Context(), session, principal, []string{"project"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := backend.prepareSkyBotProjectMain(t.Context(), selected.Session, principal)
	if err != nil || first.ConversationID == "" {
		t.Fatalf("first = %#v, %v", first, err)
	}
	second, err := backend.prepareSkyBotProjectMain(t.Context(), selected.Session, principal)
	if err != nil || second.ConversationID != first.ConversationID {
		t.Fatalf("replay = %#v, %v", second, err)
	}
	conversations, err := backend.WorkspaceAgent.ListConversations(t.Context(), principal, "workspace", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(conversations) != 1 || repository.projects[0].MainConversationID != first.ConversationID {
		t.Fatalf("conversations = %#v, %v", conversations, err)
	}
	for _, call := range repository.calls {
		if call.Operation == "project.main.bind" && call.IdempotencyKey != "project-main:project:"+first.ConversationID {
			t.Fatal("unstable binding key")
		}
	}
}

func TestLarkSkyBotProjectReusesEarliestMainCandidate(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	seedSkyBotProjectConversation(t, repository, "discussion", func(value *workspaceagent.Conversation) { value.ProjectRole = "discussion" })
	seedSkyBotProjectConversation(t, repository, "thread", func(value *workspaceagent.Conversation) { value.ThreadID = "thread" })
	seedSkyBotProjectConversation(t, repository, "later", func(value *workspaceagent.Conversation) { value.CreatedAt = time.Unix(5, 0) })
	seedSkyBotProjectConversation(t, repository, "earliest", nil)
	session.Mode, session.ProjectID, session.ConversationID = larkModeFusionBot, "project", "later"
	prepared, err := backend.prepareSkyBotProjectMain(t.Context(), session, principal)
	if err != nil || prepared.ConversationID != "earliest" {
		t.Fatalf("reuse = %#v, %v", prepared, err)
	}
}

func TestLarkSkyBotProjectSendKeepsFixedMainAndRuntime(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	seedSkyBotProjectConversation(t, repository, "main", nil)
	seedSkyBotProjectConversation(t, repository, "newer-thread", func(value *workspaceagent.Conversation) { value.ThreadID = "thread" })
	repository.projects[0].MainConversationID = "main"
	selected, err := backend.selectProject(t.Context(), session, principal, []string{"project"})
	if err != nil {
		t.Fatal(err)
	}
	session = selected.Session
	input := botchannel.Input{Text: "继续项目", IdempotencyKey: "send-project"}
	first, err := backend.submitWorkspaceTurn(executionenvironment.WithMachine(t.Context(), "local"), session, principal, input, "")
	if err != nil || first.Session.ConversationID != "main" || first.Session.RuntimeID != "codex" || first.Execution == nil {
		t.Fatalf("send = %#v, %v", first, err)
	}
	replay, err := backend.submitWorkspaceTurn(t.Context(), session, principal, input, "")
	if err != nil || replay.Execution == nil || replay.Execution.ID != first.Execution.ID {
		t.Fatalf("send replay = %#v, %v", replay, err)
	}
	detail, err := backend.WorkspaceAgent.GetConversation(t.Context(), principal, "workspace", "main")
	if err != nil || len(detail.Turns) != 1 {
		t.Fatalf("main turns = %#v, %v", detail.Turns, err)
	}
}

func TestLarkSkyBotProjectBindingConflictRestoresWinner(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	seedSkyBotProjectConversation(t, repository, "candidate", nil)
	seedSkyBotProjectConversation(t, repository, "winner", func(value *workspaceagent.Conversation) { value.CreatedAt = time.Unix(5, 0) })
	repository.conflictWinner = "winner"
	session.ProjectID = "project"
	prepared, err := backend.prepareSkyBotProjectMain(t.Context(), session, principal)
	if err != nil || prepared.ConversationID != "winner" {
		t.Fatalf("conflict = %#v, %v", prepared, err)
	}
}

func TestLarkSkyBotRestoredProjectChildReceivesMessages(t *testing.T) {
	t.Parallel()
	for _, scope := range []struct{ kind, main string }{{"discussion", "main"}, {"discussion", ""}, {"thread", "main"}} {
		kind, main := scope.kind, scope.main
		t.Run(kind+"/main="+main, func(t *testing.T) {
			backend, repository, principal, session := newSkyBotProjectsFixture(t)
			seedSkyBotProjectConversation(t, repository, "main", nil)
			seedSkyBotProjectConversation(t, repository, "child", func(value *workspaceagent.Conversation) {
				value.ParentConversationID = "main"
				if kind == "discussion" {
					value.ProjectRole = "discussion"
				} else {
					value.ThreadID = value.ID
				}
			})
			repository.projects[0].MainConversationID = main
			restored, err := backend.listSessions(t.Context(), session, principal, []string{"child"})
			if err != nil || restored.Session.ConversationID != "child" {
				t.Fatalf("restore = %#v, %v", restored, err)
			}
			kept, err := backend.newConversation(restored.Session)
			if err != nil || kept.Session.ConversationID != "child" || strings.Contains(kept.Text, "发送消息会恢复") {
				t.Fatalf("new = %#v, %v", kept, err)
			}
			result, err := backend.submitWorkspaceTurn(t.Context(), kept.Session, principal, botchannel.Input{Text: "继续子会话", IdempotencyKey: "child-send"}, "")
			if err != nil || result.Session.ConversationID != "child" || result.Execution == nil {
				t.Fatalf("send = %#v, %v", result, err)
			}
			child, childErr := backend.WorkspaceAgent.GetConversation(t.Context(), principal, "workspace", "child")
			parent, parentErr := backend.WorkspaceAgent.GetConversation(t.Context(), principal, "workspace", "main")
			if childErr != nil || parentErr != nil || len(child.Turns) != 1 || len(parent.Turns) != 0 {
				t.Fatalf("child=%#v, parent=%#v, errors=%v/%v", child.Turns, parent.Turns, childErr, parentErr)
			}
			if repository.projects[0].MainConversationID != main {
				t.Fatal("restoring child changed project main")
			}
		})
	}
}

func TestLarkSkyBotRestoredThreadWithInvalidParentSnapshotDoesNotSubmitToMain(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	seedSkyBotProjectConversation(t, repository, "main", nil)
	seedSkyBotProjectConversation(t, repository, "child", func(value *workspaceagent.Conversation) {
		value.ThreadID, value.ParentConversationID = value.ID, "main"
	})
	// fixture 的 Thread 快照引用项目 main；main 缺失时与 child 既有父绑定不一致。
	// Application 必须保留仓库准备阶段的真实拒绝，不能替换目标或补建主会话。
	restored, err := backend.listSessions(t.Context(), session, principal, []string{"child"})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := backend.prepareSkyBotProjectMain(t.Context(), restored.Session, principal)
	if err != nil || prepared.ConversationID != "child" {
		t.Fatalf("exact target = %#v, %v", prepared, err)
	}
	_, err = backend.submitWorkspaceTurn(t.Context(), prepared, principal, botchannel.Input{Text: "继续子会话", IdempotencyKey: "invalid-parent-send"}, "")
	if !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("parent snapshot mismatch = %v", err)
	}
	child, childErr := backend.WorkspaceAgent.GetConversation(t.Context(), principal, "workspace", "child")
	main, mainErr := backend.WorkspaceAgent.GetConversation(t.Context(), principal, "workspace", "main")
	if childErr != nil || mainErr != nil || len(child.Turns) != 0 || len(main.Turns) != 0 || len(repository.acceptedTargets) != 0 {
		t.Fatalf("unexpected submission: child=%#v, main=%#v, targets=%#v, errors=%v/%v", child.Turns, main.Turns, repository.acceptedTargets, childErr, mainErr)
	}
	if repository.projects[0].MainConversationID != "" {
		t.Fatal("invalid child request bound a new main")
	}
}

func TestLarkSkyBotRestoredProjectChildRejectionDoesNotSubmitToMain(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	seedSkyBotProjectConversation(t, repository, "main", nil)
	seedSkyBotProjectConversation(t, repository, "closed-child", func(value *workspaceagent.Conversation) {
		value.ThreadID, value.ParentConversationID = value.ID, "main"
	})
	repository.projects[0].MainConversationID = "main"
	// 模拟 Runner 在接收关闭 Thread 时拒绝；Application 和 IM 路由仍走真实实现。
	repository.rejectedConversation = "closed-child"
	restored, err := backend.listSessions(t.Context(), session, principal, []string{"closed-child"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = backend.submitWorkspaceTurn(t.Context(), restored.Session, principal, botchannel.Input{Text: "不可写", IdempotencyKey: "closed-child-send"}, "")
	if !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("native rejection = %v", err)
	}
	if len(repository.acceptedTargets) != 1 || repository.acceptedTargets[0] != "closed-child" {
		t.Fatalf("unexpected targets = %#v", repository.acceptedTargets)
	}
	main, err := backend.WorkspaceAgent.GetConversation(t.Context(), principal, "workspace", "main")
	if err != nil || len(main.Turns) != 0 {
		t.Fatalf("main received failed child request: %#v, %v", main.Turns, err)
	}
}

func TestLarkSkyBotRestoredInvalidProjectChildDoesNotSubmitToMain(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	seedSkyBotProjectConversation(t, repository, "main", nil)
	seedSkyBotProjectConversation(t, repository, "other-project", func(value *workspaceagent.Conversation) { value.ProjectID = "other" })
	repository.projects[0].MainConversationID = "main"
	session.Mode, session.ProjectID, session.ConversationID = larkModeFusionBot, "project", "other-project"
	result, err := backend.submitWorkspaceTurn(t.Context(), session, principal, botchannel.Input{Text: "不可写", IdempotencyKey: "invalid-child-send"}, "")
	if err != nil || result.Execution != nil || !strings.Contains(result.Text, "/conversations") {
		t.Fatalf("invalid target = %#v, %v", result, err)
	}
	if len(repository.acceptedTargets) != 0 {
		t.Fatalf("invalid target submitted: %#v", repository.acceptedTargets)
	}
}

func TestLarkSkyBotProjectFailureNeverFallsBackToLegacyProject(t *testing.T) {
	t.Parallel()
	backend, repository, principal, session := newSkyBotProjectsFixture(t)
	session.Mode, session.ProjectID, session.ConversationID = larkModeFusionBot, "old-knowledge-project", "old-conversation"
	result, err := backend.submitWorkspaceTurn(t.Context(), session, principal, botchannel.Input{Text: "send", IdempotencyKey: "send"}, "")
	if err != nil || !strings.Contains(result.Text, "/project") || result.Execution != nil {
		t.Fatalf("legacy = %#v, %v", result, err)
	}
	session.ProjectID = "project"
	repository.failOperation, repository.failure = "project.get", errors.New("runner unavailable")
	if _, err = backend.prepareSkyBotProjectMain(t.Context(), session, principal); !errors.Is(err, repository.failure) {
		t.Fatalf("failure hidden: %v", err)
	}
	conversations, err := backend.WorkspaceAgent.ListConversations(t.Context(), principal, "workspace", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(conversations) != 0 {
		t.Fatalf("failure created conversations: %#v, %v", conversations, err)
	}
}
