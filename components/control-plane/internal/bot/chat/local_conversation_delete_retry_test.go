package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type deleteRetryRPC func(context.Context, *api.Request) (*api.Response, error)

func (f deleteRetryRPC) Call(ctx context.Context, q *api.Request) (*api.Response, error) {
	return f(ctx, q)
}

type deleteRetryState struct {
	user, workspace string
	deleted         atomic.Bool
	deletes         atomic.Int32
}

func (s *deleteRetryState) call(ctx context.Context, q *api.Request) (*api.Response, error) {
	if !deleteRetryIdentityMatches(ctx, s.user) {
		return nil, status.Error(codes.PermissionDenied, "owner or generation mismatch")
	}
	if q.ConversationID != "local-child" {
		return &api.Response{Error: "not_found"}, nil
	}
	switch q.Operation {
	case "locate":
		if s.deleted.Load() {
			return &api.Response{Error: "not_found"}, nil
		}
		data, _ := json.Marshal(api.Conversation{ID: "local-child", UserID: s.user, WorkspaceID: s.workspace, Type: "agent_session"})
		return &api.Response{Data: data}, nil
	case "delete":
		if q.WorkspaceID != s.workspace {
			return &api.Response{Error: "not_found"}, nil
		}
		s.deleted.Store(true)
		if s.deletes.Add(1) == 1 {
			// 父级删除已提交；Sidecar 停止首次失败，普通 locate 随后不可见。
			return nil, status.Error(codes.Unavailable, "Sidecar stop incomplete")
		}
		return &api.Response{Data: json.RawMessage(`{"deleted":true}`)}, nil
	default:
		return nil, status.Error(codes.InvalidArgument, "unexpected operation")
	}
}

func deleteRetryIdentityMatches(ctx context.Context, user string) bool {
	md, _ := metadata.FromIncomingContext(ctx)
	owner, generation := md.Get("x-fusion-user-id"), md.Get("x-fusion-runtime-generation")
	return len(owner) == 1 && owner[0] == user && len(generation) == 1 && generation[0] == "7"
}

func deleteRetryClient(t *testing.T, user, ws string, call deleteRetryRPC) *workspace.AgentConversationClient {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	api.Register(rpc, call)
	t.Cleanup(rpc.Stop)
	go func() { _ = rpc.Serve(listener) }()
	service, err := workspace.New(workspace.Config{ResolveRuntime: func(context.Context, iam.Principal) (workspace.RuntimeAccess, error) {
		return workspace.RuntimeAccess{RuntimeEndpoint: workspace.RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	return service.AgentConversations(func(context.Context, string) (iam.Principal, error) {
		return iam.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}, nil
	})
}

func TestLocalConversationDeleteRetriesTombstoneThroughOwnerScopedRPC(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "delete-sidecar-retry")
	state := &deleteRetryState{user: user, workspace: ws}
	client := deleteRetryClient(t, user, ws, state.call)
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: client})
	service, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteConversation(t.Context(), user, ws, "local-child"); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) || !state.deleted.Load() {
		t.Fatalf("first delete must retain committed failure: deleted=%v err=%v", state.deleted.Load(), err)
	}
	for range 2 {
		if err = service.DeleteConversation(t.Context(), user, ws, "local-child"); err != nil {
			t.Fatalf("tombstone retry did not reach delete RPC: %v", err)
		}
	}
	if state.deletes.Load() != 3 {
		t.Fatalf("delete attempts=%d", state.deletes.Load())
	}
	for _, scope := range []struct{ user, workspace string }{{"00000000-0000-4000-8000-000000000099", ws}, {user, "foreign-workspace"}} {
		if err = service.DeleteConversation(t.Context(), scope.user, scope.workspace, "local-child"); !errors.Is(err, workspaceagent.ErrForbidden) {
			t.Fatalf("foreign tombstone retry must be denied: %v", err)
		}
	}
	if state.deletes.Load() != 3 {
		t.Fatal("foreign retry reached tombstone mutation")
	}
	if err = service.DeleteConversation(t.Context(), user, ws, "missing"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("missing resource became successful delete: %v", err)
	}
}

func TestLocalConversationDeleteKeepsHostedActiveRejection(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "hosted-delete-sidecar")
	service, _ := workspaceagent.New(pg)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: ws, UserID: user, Text: "hosted", IdempotencyKey: "hosted", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
		t.Fatal("hosted deletion must not call Runner")
		return api.Response{}, nil
	})})
	if err = repo.DeleteConversation(t.Context(), user, ws, accepted.Conversation.ID, time.Now()); !errors.Is(err, workspaceagent.ErrTurnActive) {
		t.Fatalf("hosted active rejection changed: %v", err)
	}
	if err = repo.DeleteConversation(t.Context(), user, "foreign", accepted.Conversation.ID, time.Now()); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("hosted foreign workspace rejection changed: %v", err)
	}
	if _, _, err = service.CancelTurn(t.Context(), user, ws, accepted.Conversation.ID, accepted.Turn.ID, accepted.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	if err = repo.DeleteConversation(t.Context(), user, ws, accepted.Conversation.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestLocalConversationDeleteDoesNotRetryLookupDependencyFailure(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "delete-lookup-failure")
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: localTransportFunc(func(_ context.Context, _ string, q api.Request) (api.Response, error) {
		if q.Operation != "locate" {
			t.Fatalf("dependency failure caused delete fallback: %s", q.Operation)
		}
		return api.Response{}, errors.New("runtime offline")
	})})
	if err := repo.DeleteConversation(t.Context(), user, ws, "local-child", time.Now()); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("lost lookup dependency failure: %v", err)
	}
}
