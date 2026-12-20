package conversationworkspace

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// 真实 RPC 回归覆盖协商、服务端重签许可及存活期收尾，防止只测 helper 却漏生产接线。
func TestSessionToolsRPCNegotiatesBeforeReplacingRemoteCatalog(t *testing.T) {
	for _, version := range []int{0, 1, 2, 3, -1} {
		t.Run(map[int]string{0: "legacy", 1: "v1", 2: "v2", 3: "v3", -1: "wrong-generation"}[version], func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			rpc := grpc.NewServer()
			t.Cleanup(rpc.Stop)
			forwarded := make(chan native.RunRequest, 1)
			api.Register(rpc, sessionToolRPC(t, version, forwarded))
			go func() { _ = rpc.Serve(listener) }()
			closed := make(chan struct{})
			client := sessionToolClient(t, listener.Addr().String(), version, closed)
			request := native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", SessionTools: &native.SessionTools{Version: 99}}
			response, err := client.CallAgentConversation(t.Context(), "user-1", api.Request{Operation: "accept", WorkspaceID: request.WorkspaceID, Accept: &api.Accept{}, Native: &request})
			if version < 0 {
				if err == nil {
					t.Fatal("wrong generation accepted")
				}
				select {
				case <-forwarded:
					t.Fatal("wrong generation forwarded request")
				default:
				}
				return
			}
			if err != nil || response.Error != "" {
				t.Fatalf("accept failed: %v", err)
			}
			got := <-forwarded
			if (got.SessionTools != nil) != (version > 0) || got.RuntimeGeneration != 7 {
				t.Fatal("caller grant or unsupported tools reached the runner")
			}
			if version == 0 {
				return
			}
			if got.SessionTools.Version != version {
				t.Fatal("negotiated version lost")
			}
			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				t.Fatal("terminal turn leaked its session authorization grant")
			}
		})
	}
}

func sessionToolRPC(t *testing.T, version int, forwarded chan<- native.RunRequest) conversationRPCFunc {
	t.Helper()
	return func(ctx context.Context, q *api.Request) (*api.Response, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		if owner, generation := md.Get("x-fusion-user-id"), md.Get("x-fusion-runtime-generation"); len(owner) != 1 || owner[0] != "user-1" || len(generation) != 1 || generation[0] != "7" {
			t.Error("session capability negotiation lost its runtime scope")
		}
		var value any
		switch q.Operation {
		case api.OperationSessionToolsCapabilities:
			if version == 0 {
				return &api.Response{Error: "invalid"}, nil
			}
			generation := uint64(7)
			if version < 0 {
				generation = 8
			}
			versions := []int{native.SessionToolsVersion}
			if version >= 2 {
				versions = append(versions, native.SessionToolsProjectVersion)
			}
			if version == 3 {
				versions = append(versions, native.SessionToolsDispatchVersion)
			}
			value = api.SessionToolsCapabilities{Versions: versions, RuntimeGeneration: generation}
		case "accept":
			forwarded <- *q.Native
			value = api.Acceptance{Turn: api.Turn{ID: "turn-1"}}
		case "get":
			value = api.Detail{Turns: []api.Turn{{ID: "turn-1", Status: "succeeded"}}}
		default:
			return &api.Response{Error: "invalid"}, nil
		}
		data, err := json.Marshal(value)
		return &api.Response{Data: data}, err
	}
}

func sessionToolClient(t *testing.T, address string, version int, closed chan struct{}) *AgentConversationClient {
	t.Helper()
	service, err := New(Config{
		ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
			return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + address, Generation: 7}}, nil
		},
		AgentSessionModels: agentModelBridgeFunc(func(_ context.Context, _, _, _ string, model native.Model) (native.Model, func(), error) {
			return model, func() {}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
	client.Authorize = func(context.Context, iam.Principal, string, string, string) error { return nil }
	client.Capabilities = func(_ context.Context, _ iam.Principal, request native.RunRequest, _ api.Accept) ([]native.MCPServer, string, func(), error) {
		if (request.SessionTools != nil) != (version > 0) {
			t.Error("remote catalog was built before session tool negotiation")
		}
		return nil, "", func() {}, nil
	}
	var once sync.Once
	client.LocalSessionTools = func(_ context.Context, _ iam.Principal, _ native.RunRequest, _ api.Accept, negotiated int) (native.SessionTools, func(), error) {
		if version <= 0 {
			t.Error("legacy runner received a session grant")
		}
		grant := validLocalSessionTools()
		grant.Version = negotiated
		return grant, func() { once.Do(func() { close(closed) }) }, nil
	}
	return client
}
