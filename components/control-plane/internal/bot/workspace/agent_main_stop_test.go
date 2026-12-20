package conversationworkspace

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func TestMainTurnStopWorkspaceTransportUsesCancelScopeWithoutExecutionGrants(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	t.Cleanup(rpc.Stop)
	var calls, grants atomic.Int32
	api.Register(rpc, conversationRPCFunc(func(ctx context.Context, q *api.Request) (*api.Response, error) {
		calls.Add(1)
		md, _ := metadata.FromIncomingContext(ctx)
		if q.Native != nil || q.WorkspaceID != "workspace-1" || q.ConversationID != "main" || q.TurnID != "current" || q.ExpectedRevision != 5 || md.Get("x-fusion-runtime-generation")[0] != "7" || md.Get("x-fusion-user-id")[0] != "user-1" {
			t.Error("stop did not retain ordinary cancel identity and revision scope")
		}
		return mainInputRPCData(map[string]any{"turn": api.Turn{ID: q.TurnID, Status: "canceled"}}), nil
	}))
	go func() { _ = rpc.Serve(listener) }()
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
	}, AgentSessionModels: agentModelBridgeFunc(func(_ context.Context, _, _, _ string, m native.Model) (native.Model, func(), error) {
		grants.Add(1)
		return m, func() {}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
	for _, operation := range []string{"cancel", api.OperationMainTurnStop} {
		q := api.Request{Operation: operation, WorkspaceID: "workspace-1", ConversationID: "main", TurnID: "current", ExpectedRevision: 5}
		if reply, err := client.CallAgentConversation(t.Context(), "user-1", q); err != nil || reply.Error != "" {
			t.Fatalf("stop transport failed: %+v %v", reply, err)
		}
		if _, err := client.CallAgentConversation(t.Context(), "other-user", q); !errors.Is(err, ErrForbidden) {
			t.Fatalf("foreign owner stop: %v", err)
		}
	}
	if calls.Load() != 2 || grants.Load() != 0 {
		t.Fatalf("stop side effects: calls=%d modelGrants=%d", calls.Load(), grants.Load())
	}
}
