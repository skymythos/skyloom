package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync/atomic"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
)

// 长请求期间运行代次或授权改变后，即使旧 Runner 返回 200，仍须拒绝旧基线。
func TestStateWatchRechecksGenerationAndAuthorizationAfterRPC(t *testing.T) {
	for _, scenario := range []string{"current", "generation_changed", "access_revoked", "forged_generation", "wrong_workspace"} {
		t.Run(scenario, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			rpc := grpc.NewServer()
			t.Cleanup(rpc.Stop)
			var generation atomic.Uint64
			generation.Store(7)
			var revoked atomic.Bool
			api.Register(rpc, conversationRPCFunc(func(_ context.Context, request *api.Request) (*api.Response, error) {
				snapshot := api.StateChangeSnapshot{SourceEpoch: "source", RuntimeGeneration: 7, WorkspaceID: request.WorkspaceID}
				switch scenario {
				case "generation_changed":
					generation.Store(8)
				case "access_revoked":
					revoked.Store(true)
				case "forged_generation":
					snapshot.RuntimeGeneration = 6
				case "wrong_workspace":
					snapshot.WorkspaceID = "another-workspace"
				}
				data, _ := json.Marshal(snapshot)
				return &api.Response{Data: data}, nil
			}))
			go func() { _ = rpc.Serve(listener) }()
			service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
				return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: generation.Load()}}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) {
				if revoked.Load() {
					return iam.Principal{}, errors.New("revoked")
				}
				return memberPrincipal(), nil
			})
			_, err = client.CallAgentConversation(t.Context(), "user-1", api.Request{Operation: api.OperationStateWatch, WorkspaceID: "workspace-1"})
			if scenario == "current" && err != nil {
				t.Fatal(err)
			}
			if scenario != "current" && err == nil {
				t.Fatal("stale or unauthorized state accepted")
			}
		})
	}
}
