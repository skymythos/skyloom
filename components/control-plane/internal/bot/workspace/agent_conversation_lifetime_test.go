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
	"google.golang.org/grpc/status"
)

func unlimitedGrantFixture(t *testing.T, state func() string, lostAccept bool) (*AgentConversationClient, api.Request, <-chan struct{}, <-chan struct{}) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	var shutdown atomic.Bool
	var once sync.Once
	absent := make(chan struct{})
	t.Cleanup(func() {
		shutdownConversationMonitorFixture(rpc, &shutdown, absent, state() == "unreachable" || state() == "missing")
	})
	checks, closed := make(chan struct{}, 8), make(chan struct{})
	api.Register(rpc, conversationRPCFunc(func(_ context.Context, q *api.Request) (*api.Response, error) {
		if shutdown.Load() {
			once.Do(func() { close(absent) })
			return &api.Response{Error: "not_found"}, nil
		}
		if q.Operation == "accept" {
			if lostAccept {
				return nil, status.Error(codes.Unavailable, "accept response lost")
			}
			data, _ := json.Marshal(api.Acceptance{Turn: api.Turn{ID: "turn-1"}})
			return &api.Response{Data: data}, nil
		}
		select {
		case checks <- struct{}{}:
		default:
		}
		current := state()
		if current == "unreachable" {
			return nil, status.Error(codes.Unavailable, "runtime unreachable")
		}
		detail := api.Detail{Turns: []api.Turn{{ID: "turn-1", Status: current}}}
		if current == "missing" {
			detail.Turns = nil
		}
		data, _ := json.Marshal(detail)
		return &api.Response{Data: data}, nil
	}))
	go func() { _ = rpc.Serve(listener) }()
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
	}, AgentSessionModels: agentModelBridgeFunc(func(ctx context.Context, _, _, _ string, model native.Model) (native.Model, func(), error) {
		if _, bounded := ctx.Deadline(); bounded {
			t.Error("unlimited turn received a fixed grant deadline")
		}
		return model, func() { close(closed) }, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
	client.lifetimeLimit = 2500 * time.Millisecond
	request := api.Request{Operation: "accept", WorkspaceID: "workspace-1", Accept: &api.Accept{}, Native: &native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1"}}
	return client, request, checks, closed
}

func shutdownConversationMonitorFixture(rpc *grpc.Server, shutdown *atomic.Bool, absent <-chan struct{}, wait bool) {
	if wait {
		shutdown.Store(true)
		select {
		case <-absent:
		case <-time.After(2 * time.Second):
		}
	}
	// 等待正在发送的终态/not_found响应写完，避免fixture退出制造新的传输失败。
	rpc.GracefulStop()
}

func TestUnlimitedConversationGrantRenewsOnlyConfirmedActiveTurn(t *testing.T) {
	for _, tc := range []struct{ active, after string }{{"running", "succeeded"}, {"queued", "unreachable"}, {"running", "missing"}} {
		t.Run(tc.active+"_"+tc.after, func(t *testing.T) {
			var finished atomic.Bool
			client, request, checks, closed := unlimitedGrantFixture(t, func() string {
				if finished.Load() {
					return tc.after
				}
				return tc.active
			}, false)
			defer finished.Store(true)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if _, err := client.CallAgentConversation(ctx, "user-1", request); err != nil {
				t.Fatal(err)
			}
			cancel() // 接收 RPC 断开不能结束仍活动的任务授权。
			for range 3 {
				select {
				case <-checks:
				case <-closed:
					t.Fatal("confirmed active grant expired at a fixed elapsed time")
				case <-time.After(5 * time.Second):
					t.Fatal("active grant stopped reconciling")
				}
			}
			finished.Store(true)
			select {
			case <-closed:
			case <-time.After(6 * time.Second):
				t.Fatal("unconfirmed or terminal grant was not reclaimed")
			}
		})
	}
}

func TestUnlimitedConversationLostAcceptanceCannotLeakGrant(t *testing.T) {
	client, request, checks, closed := unlimitedGrantFixture(t, func() string { return "unreachable" }, true)
	if _, err := client.CallAgentConversation(t.Context(), "user-1", request); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("lost acceptance result = %v", err)
	}
	select {
	case <-closed:
	case <-time.After(6 * time.Second):
		t.Fatal("lost acceptance kept an unconfirmed unlimited grant")
	}
	select {
	case <-checks:
	default:
		t.Fatal("grant was reclaimed without attempting reconciliation")
	}
}

func TestConversationGrantExplicitTimeoutCannotBeExtended(t *testing.T) {
	client := &AgentConversationClient{lifetimeLimit: time.Second}
	lifetime, cancel, confirm := client.grantLifetime(t.Context(), 1)
	defer cancel()
	deadline, bounded := lifetime.Deadline()
	if !bounded || time.Until(deadline) > time.Second {
		t.Fatal("explicit execution timeout was not bounded")
	}
	confirm()
	if after, _ := lifetime.Deadline(); !deadline.Equal(after) {
		t.Fatal("activity extended an explicit execution timeout")
	}
}
