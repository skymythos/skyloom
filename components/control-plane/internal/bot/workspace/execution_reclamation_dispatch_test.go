package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func TestDispatchReclamationUsesOnlyAuthorizedSourceAndGeneration(t *testing.T) {
	ref := RegisteredTurn{RootID: "root", RegistrationID: "activation", Kind: ReclaimCoordinator, OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "main", TurnID: "turn", TargetKind: "development_environment", TargetID: "env", Generation: 7}
	authority := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: "owner", WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main", Epoch: 1}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	t.Cleanup(server.Stop)
	calls := 0
	api.Register(server, conversationRPCFunc(func(ctx context.Context, request *api.Request) (*api.Response, error) {
		calls++
		md, _ := metadata.FromIncomingContext(ctx)
		if len(md.Get("x-fusion-user-id")) != 1 || md.Get("x-fusion-user-id")[0] != "owner" || len(md.Get("x-fusion-runtime-generation")) != 1 || md.Get("x-fusion-runtime-generation")[0] != "7" {
			t.Error("owner or generation changed")
		}
		var command api.ProjectDispatchCommand
		if json.Unmarshal(request.Value, &command) != nil || command.Authority != authority || request.WorkspaceID != "ws" || request.ProjectID != "project" || request.ConversationID != "main" {
			t.Error("scope changed")
		}
		switch request.Operation {
		case api.DispatchSources:
			return &api.Response{Data: json.RawMessage(`["source"]`)}, nil
		case api.DispatchStopSource:
			if command.SourceTurnID != "source" {
				t.Error("source changed")
			}
			return &api.Response{Data: json.RawMessage(`{}`)}, nil
		default:
			t.Error("unexpected operation")
			return &api.Response{Error: "forbidden"}, nil
		}
	}))
	go func() { _ = server.Serve(listener) }()
	generation := uint64(7)
	port, err := NewExecutionReclaimer(func(_ context.Context, value RegisteredTurn) (RegisteredTurn, error) {
		if value.SourceTurnID != "" && value.SourceTurnID != "source" {
			return RegisteredTurn{}, ErrForbidden
		}
		return value, nil
	}, func(context.Context, RegisteredTurn) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: generation}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sources, err := port.ReclaimDispatchSources(t.Context(), ref, authority)
	if err != nil || len(sources) != 1 || sources[0] != "source" {
		t.Fatalf("sources: %v %v", sources, err)
	}
	ref.SourceTurnID = "source"
	if err = port.ReclaimDispatchSource(t.Context(), ref, authority); err != nil {
		t.Fatal(err)
	}
	ref.SourceTurnID = "foreign"
	if err = port.ReclaimDispatchSource(t.Context(), ref, authority); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign source: %v", err)
	}
	ref.SourceTurnID = "source"
	authority.WorkspaceID = "foreign"
	if err = port.ReclaimDispatchSource(t.Context(), ref, authority); !errors.Is(err, ErrForbidden) || calls != 2 {
		t.Fatalf("foreign scope: %v, calls %d", err, calls)
	}
	authority.WorkspaceID = "ws"
	generation++
	if err = port.ReclaimDispatchSource(t.Context(), ref, authority); !errors.Is(err, ErrUnavailable) || calls != 2 {
		t.Fatalf("changed generation: %v, calls %d", err, calls)
	}
}
