package agentconversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
)

type projectBarrierExecutor struct {
	started chan native.RunRequest
	mu      sync.Mutex
	release map[string]chan struct{}
}

func newProjectBarrierExecutor() *projectBarrierExecutor {
	return &projectBarrierExecutor{started: make(chan native.RunRequest, 16), release: map[string]chan struct{}{}}
}

func (e *projectBarrierExecutor) Run(ctx context.Context, request native.RunRequest, emit func(native.Event) error) error {
	e.mu.Lock()
	release := make(chan struct{})
	e.release[request.TurnID] = release
	e.mu.Unlock()
	e.started <- request
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-release:
		return emit(native.Event{Sequence: 1, Kind: "completed", Text: "完成 " + request.TurnID})
	}
}

func (e *projectBarrierExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

func (e *projectBarrierExecutor) complete(t *testing.T, turnID string) {
	t.Helper()
	testConvPollUntil(t, time.Second, time.Millisecond, func() bool {
		e.mu.Lock()
		release := e.release[turnID]
		e.mu.Unlock()
		if release != nil {
			close(release)
			return true
		}
		return false
	}, func() {
		t.Fatalf("turn %s did not reach executor", turnID)
	})
}

type projectGRPCFixture struct {
	store    *Store
	server   *Server
	grpc     *grpc.Server
	listener *bufconn.Listener
	client   *grpc.ClientConn
	ctx      context.Context
}

func openProjectGRPCFixture(t *testing.T, executor Executor) *projectGRPCFixture {
	t.Helper()
	store := openTest(t)
	server, err := NewServer(context.Background(), store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer()
	api.Register(grpcServer, server)
	go func() { _ = grpcServer.Serve(listener) }()
	client, err := grpc.NewClient("passthrough:///agentconversation", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	fixture := &projectGRPCFixture{store: store, server: server, grpc: grpcServer, listener: listener, client: client, ctx: metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))}
	t.Cleanup(func() {
		client.Close()
		grpcServer.Stop()
		listener.Close()
		server.Close()
	})
	return fixture
}

func (f *projectGRPCFixture) call(t *testing.T, request api.Request, target any) {
	t.Helper()
	response, err := api.Call(f.ctx, f.client, request)
	if err != nil || response.Error != "" {
		t.Fatalf("RPC %s = %v, %s", request.Operation, err, response.Error)
	}
	if target != nil && json.Unmarshal(response.Data, target) != nil {
		t.Fatalf("RPC %s returned invalid data: %s", request.Operation, response.Data)
	}
}

func grpcProject(t *testing.T, fixture *projectGRPCFixture, id string) api.Project {
	t.Helper()
	project := api.Project{Kind: "repository", ID: id, UserID: "owner", WorkspaceID: "workspace", Name: id, RootPath: filepath.Join(t.TempDir(), id)}
	var created api.Project
	fixture.call(t, api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: id, IdempotencyKey: "create-" + id, Value: encode(project)}, &created)
	return created
}

func grpcPrepareConversation(t *testing.T, fixture *projectGRPCFixture, projectID, conversationID string) api.Conversation {
	t.Helper()
	now := time.Now().UTC()
	conversation := api.Conversation{ID: conversationID, UserID: "owner", WorkspaceID: "workspace", ProjectID: projectID, Type: "agent_session", Title: "新会话", RuntimeID: "codex", EnvironmentGeneration: 7, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if projectID != "" {
		conversation.ProjectRole = "discussion"
	}
	var prepared api.Conversation
	fixture.call(t, api.Request{Operation: "prepare", WorkspaceID: "workspace", Value: encode(conversation)}, &prepared)
	return prepared
}

func grpcAcceptTurn(t *testing.T, fixture *projectGRPCFixture, conversation api.Conversation, turnID string) {
	t.Helper()
	now := time.Now().UTC()
	sum := sha256.Sum256([]byte(turnID))
	accepted := api.Accept{Conversation: conversation, Message: api.Message{ID: turnID + "-message", ConversationID: conversation.ID, TurnID: turnID, Role: "user", Text: "执行 " + turnID, CreatedAt: now}, Turn: api.Turn{ID: turnID, ConversationID: conversation.ID, WorkspaceID: conversation.WorkspaceID, UserID: "owner", MessageID: turnID + "-message", RequestSHA256: hex.EncodeToString(sum[:]), Model: json.RawMessage(`{"modelId":"test"}`), CreatedAt: now}, Job: json.RawMessage(`{}`)}
	fixture.call(t, api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "accept-" + turnID, Accept: &accepted, Native: &native.RunRequest{WorkspaceID: "workspace", ConversationID: conversation.ID, TurnID: turnID, RuntimeID: "codex", RuntimeGeneration: 7, TimeoutSeconds: 10, Prompt: accepted.Message.Text, ActionMode: "automatic"}}, nil)
}

func waitProjectTurn(t *testing.T, store *Store, conversationID, turnID, status string) api.Turn {
	t.Helper()
	var out api.Turn
	testConvPollUntil(t, 3*time.Second, 5*time.Millisecond, func() bool {
		detail, err := store.Detail(t.Context(), "workspace", conversationID)
		if err != nil {
			t.Fatal(err)
		}
		for _, turn := range detail.Turns {
			if turn.ID == turnID && turn.Status == status {
				out = turn
				return true
			}
		}
		return false
	}, func() {
		t.Fatalf("turn %s did not become %s", turnID, status)
	})
	return out
}

func TestProjectGRPCParallelSessionsCancelIsolationAndMemoryRefresh(t *testing.T) {
	executor := newProjectBarrierExecutor()
	fixture := openProjectGRPCFixture(t, executor)
	project := grpcProject(t, fixture, "project-a")
	first := grpcPrepareConversation(t, fixture, project.ID, "conversation-a")
	second := grpcPrepareConversation(t, fixture, project.ID, "conversation-b")
	grpcAcceptTurn(t, fixture, first, "turn-a")
	grpcAcceptTurn(t, fixture, second, "turn-b")

	started := map[string]native.RunRequest{}
	for len(started) < 2 {
		select {
		case request := <-executor.started:
			started[request.TurnID] = request
		case <-time.After(time.Second):
			t.Fatal("project sessions did not overlap in Executor.Run")
		}
	}
	runningA := waitProjectTurn(t, fixture.store, first.ID, "turn-a", "running")
	waitProjectTurn(t, fixture.store, second.ID, "turn-b", "running")
	var conversations []api.Conversation
	fixture.call(t, api.Request{Operation: "list", WorkspaceID: "workspace"}, &conversations)
	if len(conversations) != 2 || conversations[0].RunningTurnCount != 1 || conversations[1].RunningTurnCount != 1 {
		t.Fatalf("running projections = %#v", conversations)
	}
	var runningDetail api.Detail
	fixture.call(t, api.Request{Operation: "get", WorkspaceID: "workspace", ConversationID: first.ID}, &runningDetail)
	if runningDetail.Conversation.RunningTurnCount != 1 {
		t.Fatalf("detail running projection = %#v", runningDetail.Conversation)
	}
	fixture.call(t, api.Request{Operation: "cancel", WorkspaceID: "workspace", ConversationID: first.ID, TurnID: "turn-a", ExpectedRevision: runningA.Revision}, nil)
	waitProjectTurn(t, fixture.store, first.ID, "turn-a", "canceled")
	executor.complete(t, "turn-b")
	waitProjectTurn(t, fixture.store, second.ID, "turn-b", "succeeded")

	memory := api.ProjectMemory{ID: "shared-memory", ProjectID: project.ID, Title: "共享决定", Content: "执行 turn-b-next 时采用唯一项目记忆-ALPHA", SourceConversationID: second.ID, SourceTurnID: "turn-b"}
	fixture.call(t, api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "memory-alpha", Value: encode(memory)}, nil)
	grpcAcceptTurn(t, fixture, second, "turn-b-next")
	var next native.RunRequest
	select {
	case next = <-executor.started:
	case <-time.After(time.Second):
		t.Fatal("next turn did not execute")
	}
	if next.TurnID != "turn-b-next" || !strings.Contains(next.Context, "唯一项目记忆-ALPHA") || !strings.Contains(next.Context, "id=shared-memory") {
		t.Fatalf("next project context = %q", next.Context)
	}
	executor.complete(t, next.TurnID)
	waitProjectTurn(t, fixture.store, second.ID, next.TurnID, "succeeded")

	otherProject := grpcProject(t, fixture, "project-other")
	other := grpcPrepareConversation(t, fixture, otherProject.ID, "conversation-other")
	grpcAcceptTurn(t, fixture, other, "turn-other")
	otherRequest := <-executor.started
	if strings.Contains(otherRequest.Context, "唯一项目记忆-ALPHA") || strings.Contains(otherRequest.Context, "shared-memory") {
		t.Fatalf("memory leaked across projects: %q", otherRequest.Context)
	}
	executor.complete(t, otherRequest.TurnID)
}
