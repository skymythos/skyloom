package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmcp"
	workspaceschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workspace"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/runtimebridge"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

type firstTurnPrincipal struct{ principal identity.Principal }

func (p firstTurnPrincipal) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return p.principal, nil
}

type firstTurnSnapshotReader struct{}

func (firstTurnSnapshotReader) GetSnapshot(context.Context, identity.Principal, string) (personalmemory.Snapshot, error) {
	return personalmemory.Snapshot{}, workspaceagent.ErrNotFound
}

// 会话、项目、准入与幂等使用真实 PostgreSQL / Runner gRPC / SQLite；模型与执行器使用已有替身。
func TestFirstProjectTurnWithCollaborationToolsReachesRunnerAcceptance(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = workspaceschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	hosted, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = hosted.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	address := startDualEndRunner(t)
	principal := identity.Principal{SubjectID: dualEndOwner, Status: identity.UserActive, WorkspaceIDs: []string{"workspace"}}
	sessions, err := conversationworkspace.New(conversationworkspace.Config{AgentSessionModels: dualEndModels{}, ResolveRuntime: func(context.Context, identity.Principal) (conversationworkspace.RuntimeAccess, error) {
		return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: "http://" + address, Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	client := sessions.AgentConversations(func(context.Context, string) (identity.Principal, error) { return principal, nil })
	repository, err := workspaceagent.NewLocalConversationRepository(workspaceagent.LocalConversationRepositoryConfig{Repository: hosted, Transport: client, Prepare: func(_ context.Context, request workspaceagent.AcceptRequest) (native.RunRequest, error) {
		return native.RunRequest{WorkspaceID: request.Conversation.WorkspaceID, ConversationID: request.Conversation.ID, TurnID: request.Turn.ID, RuntimeID: request.Conversation.RuntimeID, Model: native.Model{Protocol: "openai-responses", ModelID: "fixture"}, Prompt: request.Message.Text, ActionMode: string(request.Conversation.ActionMode), TimeoutSeconds: 30}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	members := &uncommittedContractMembers{}
	tools, _ := runtimebridge.New(&collaboration.Service{})
	tools.AttachLed(webLedBridge{auto: &roleAutoRuntime{roles: members}})
	registry, err := sessionmcp.New("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: &platformAssistantRuntimeFixture{}, Principals: firstTurnPrincipal{principal}, PersonalMemory: firstTurnSnapshotReader{}, Models: dualEndApplicationModels{}, WorkerID: "first-turn", SessionCapabilities: registry, CollaborationTools: tools})
	if err != nil {
		t.Fatal(err)
	}
	client.Capabilities = worker.LocalCapabilities
	turns, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	project := api.Project{ID: "common-tools", UserID: principal.SubjectID, WorkspaceID: "workspace", Name: "common-tools", RootPath: "/workspace/projects/common-tools", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	value, _ := json.Marshal(project)
	if reply, callErr := client.CallAgentConversation(t.Context(), principal.SubjectID, api.Request{Operation: "project.create", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "project", Value: value}); callErr != nil || reply.Error != "" {
		t.Fatalf("project admission: %v, %s", callErr, reply.Error)
	}
	model, _ := (dualEndApplicationModels{}).Lock(t.Context())
	request := workspaceagent.StartTurnRequest{WorkspaceID: project.WorkspaceID, UserID: principal.SubjectID, ProjectID: project.ID, RuntimeID: "codex", AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 7, Text: "查看当前项目", IdempotencyKey: "first-project-message", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: strings.Repeat("a", 64), Model: model}
	accepted, err := turns.StartTurn(t.Context(), request)
	if err != nil {
		t.Fatalf("first project message must be accepted: %v", err)
	}
	if accepted.Conversation.ProjectID != project.ID || accepted.Turn.ID == "" || members.reads != 0 {
		t.Fatalf("wrong first admission: %+v, reads=%d", accepted.Conversation, members.reads)
	}
	duplicate, err := turns.StartTurn(t.Context(), request)
	if err != nil || duplicate.Turn.ID != accepted.Turn.ID || duplicate.Conversation.ID != accepted.Conversation.ID {
		t.Fatalf("first message retry lost idempotency: %+v, %v", duplicate, err)
	}
	detail, err := repository.GetConversation(t.Context(), principal.SubjectID, project.WorkspaceID, accepted.Conversation.ID)
	if err != nil || len(detail.Turns) != 1 || len(detail.Messages) < 1 || detail.Messages[0].Text != request.Text {
		t.Fatalf("Runner did not persist the original first message: %+v, %v", detail, err)
	}
}
