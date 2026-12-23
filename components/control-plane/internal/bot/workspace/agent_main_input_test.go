package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// 走真实 workspace Client 和 gRPC 传输，不能用直接调用 Server 绕过代次及租约准备。
func TestMainInputWorkspaceTransportPreparesGenerationAndScopesGrantLifetime(t *testing.T) {
	for _, mode := range []string{"idle", "busy", "busy-same-candidate", "lost-idle", "lost-busy"} {
		t.Run(mode, func(t *testing.T) { verifyMainInputWorkspaceTransport(t, mode) })
	}
}

func verifyMainInputWorkspaceTransport(t *testing.T, mode string) {
	t.Helper()
	busy := mode == "busy" || mode == "busy-same-candidate" || mode == "lost-busy"
	lost := mode == "lost-idle" || mode == "lost-busy"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	var completed, shutdown atomic.Bool
	var closes, opens, cancels atomic.Int32
	checks, absent := make(chan struct{}, 8), make(chan struct{})
	var absentOnce sync.Once
	api.Register(rpc, conversationRPCFunc(func(ctx context.Context, q *api.Request) (*api.Response, error) {
		if shutdown.Load() {
			absentOnce.Do(func() { close(absent) })
			return &api.Response{Error: "not_found"}, nil
		}
		if q.Operation == api.OperationMainInputAccept {
			md, _ := metadata.FromIncomingContext(ctx)
			if q.Native == nil || q.Native.RuntimeGeneration != 7 || len(md.Get("x-fusion-runtime-generation")) != 1 || md.Get("x-fusion-runtime-generation")[0] != "7" {
				return &api.Response{Error: "invalid"}, nil
			}
			if q.Native.Model.APIKey != "prepared-model" || len(q.Native.MCPServers) != 1 || len(q.Native.LarkCLI) != 1 || q.Native.LarkCLI[0].Token != "prepared-cli" || len(q.Native.GitCredentials) != 1 || q.Native.GitCredentials[0].Token != "prepared-git" {
				t.Error("main input bypassed trusted model, capability, CLI or Git preparation")
			}
			if lost {
				return nil, status.Error(codes.Unavailable, "acceptance response lost")
			}
			turn := "candidate"
			if busy && mode != "busy-same-candidate" {
				turn = "existing-main"
			}
			accepted := api.Acceptance{Turn: api.Turn{ID: turn}}
			if busy {
				accepted.MainInput = &api.MainInputReceipt{ID: "input", TurnID: turn, State: api.MainInputReceived}
			}
			return mainInputRPCData(accepted), nil
		}
		if q.Operation == "cancel" {
			cancels.Add(1)
			t.Error("grant cleanup must not cancel the pre-existing main execution")
		}
		select {
		case checks <- struct{}{}:
		default:
		}
		turn, state := "candidate", "running"
		if busy {
			turn = "existing-main"
		}
		if completed.Load() {
			state = "succeeded"
		}
		return mainInputRPCData(api.Detail{Turns: []api.Turn{{ID: turn, Status: state, Revision: 1}}}), nil
	}))
	go func() { _ = rpc.Serve(listener) }()
	t.Cleanup(func() {
		shutdownConversationMonitorFixture(rpc, &shutdown, absent, lost && busy)
	})
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
	}, AgentSessionModels: agentModelBridgeFunc(func(_ context.Context, _, _, _ string, model native.Model) (native.Model, func(), error) {
		opens.Add(1)
		model.APIKey = "prepared-model"
		return model, func() { closes.Add(1) }, nil
	}), AgentGitCredentials: func(context.Context, iam.Principal) ([]native.GitCredential, error) {
		return []native.GitCredential{{Token: "prepared-git"}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
	client.lifetimeLimit = 1500 * time.Millisecond
	client.Capabilities = func(context.Context, iam.Principal, native.RunRequest, api.Accept) ([]native.MCPServer, string, func(), error) {
		return []native.MCPServer{{Name: "prepared-tools"}}, "", func() { closes.Add(1) }, nil
	}
	client.LarkCLI = func(context.Context, iam.Principal, native.RunRequest, api.Accept) ([]native.LarkCLIConnection, func(), error) {
		return []native.LarkCLIConnection{{Token: "prepared-cli"}}, func() { closes.Add(1) }, nil
	}
	request := api.Request{Operation: api.OperationMainInputAccept, WorkspaceID: "workspace-1", Accept: &api.Accept{}, Native: &native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "candidate"}}
	reply, err := client.CallAgentConversation(t.Context(), "user-1", request)
	if lost {
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("lost acceptance response: %+v %v", reply, err)
		}
	} else if err != nil || reply.Error != "" {
		t.Fatalf("main input failed real workspace transport: %+v %v", reply, err)
	}
	if opens.Load() != 1 {
		t.Fatalf("trusted grant preparation calls=%d, want 1", opens.Load())
	}
	if busy && !lost {
		if closes.Load() != 3 {
			t.Fatalf("unused busy-input grants leaked: %d/3 closed", closes.Load())
		}
		return
	}
	if closes.Load() != 0 {
		t.Fatal("uncertain or executing idle acceptance lost its grant at HTTP return")
	}
	select {
	case <-checks:
	case <-time.After(3 * time.Second):
		t.Fatal("unknown acceptance was not reconciled against original candidate turn")
	}
	if !busy && closes.Load() != 0 {
		t.Fatal("confirmed active idle execution lost its grants")
	}
	completed.Store(!busy)
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
waitRelease:
	for closes.Load() != 3 {
		select {
		case <-deadline.C:
			break waitRelease
		case <-ticker.C:
		}
	}
	if closes.Load() != 3 || cancels.Load() != 0 {
		t.Fatalf("grant release closed=%d/3 cancelled=%d", closes.Load(), cancels.Load())
	}
}

func mainInputRPCData(value any) *api.Response {
	raw, _ := json.Marshal(value)
	return &api.Response{Data: raw}
}
