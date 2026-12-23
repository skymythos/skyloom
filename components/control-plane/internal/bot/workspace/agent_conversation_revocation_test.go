package conversationworkspace

import (
	"context"
	"encoding/json"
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

type revokedDisconnectedTurn struct {
	reachable, allowed, canceled atomic.Bool
	cancelCalls                  atomic.Int32
	closed, revoked, terminal    chan struct{}
	revokeOnce, terminalOnce     sync.Once
}

func (f *revokedDisconnectedTurn) call(_ context.Context, q *api.Request) (*api.Response, error) {
	var data any
	if q.Operation == "accept" {
		data = api.Acceptance{Turn: api.Turn{ID: "turn-1"}}
	} else if !f.reachable.Load() {
		return nil, status.Error(codes.Unavailable, "temporary disconnection")
	} else if q.Operation == "cancel" {
		if f.cancelCalls.Add(1) == 1 {
			return nil, status.Error(codes.Unavailable, "first cancellation unavailable")
		}
		f.canceled.Store(true)
		f.terminalOnce.Do(func() { close(f.terminal) })
		data = map[string]any{"turn": api.Turn{ID: "turn-1", Status: "canceled"}}
	} else {
		state := "running"
		if f.canceled.Load() {
			state = "canceled"
			f.terminalOnce.Do(func() { close(f.terminal) })
		}
		data = api.Detail{Turns: []api.Turn{{ID: "turn-1", Status: state, Revision: 7}}}
	}
	raw, _ := json.Marshal(data)
	return &api.Response{Data: raw}, nil
}

func (f *revokedDisconnectedTurn) client(t *testing.T) *AgentConversationClient {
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
		wait := true
		select {
		case <-f.terminal:
			wait = false
		default:
		}
		shutdownConversationMonitorFixture(rpc, &shutdown, absent, wait)
	})
	api.Register(rpc, conversationRPCFunc(func(ctx context.Context, q *api.Request) (*api.Response, error) {
		if shutdown.Load() {
			once.Do(func() { close(absent) })
			return &api.Response{Error: "not_found"}, nil
		}
		return f.call(ctx, q)
	}))
	go func() { _ = rpc.Serve(listener) }()
	s, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
	}, AgentSessionModels: agentModelBridgeFunc(func(context.Context, string, string, string, native.Model) (native.Model, func(), error) {
		return native.Model{}, func() { close(f.closed) }, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	client := s.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
	client.lifetimeLimit = 1300 * time.Millisecond
	client.Authorize = func(context.Context, iam.Principal, string, string, string) error {
		if !f.allowed.Load() {
			f.revokeOnce.Do(func() { close(f.revoked) })
			return ErrForbidden
		}
		return nil
	}
	return client
}

func TestUnlimitedConversationRevocationSurvivesExpiredGrantAndDisconnection(t *testing.T) {
	f := &revokedDisconnectedTurn{closed: make(chan struct{}), revoked: make(chan struct{}), terminal: make(chan struct{})}
	f.allowed.Store(true)
	client := f.client(t)
	t.Cleanup(func() { f.reachable.Store(true); f.canceled.Store(true) })
	request := api.Request{Operation: "accept", WorkspaceID: "workspace-1", Accept: &api.Accept{}, Native: &native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1"}}
	if _, err := client.CallAgentConversation(t.Context(), "user-1", request); err != nil {
		t.Fatal(err)
	}
	waitRevokedTurnSignal(t, f.closed, "unconfirmed grant was not released")
	f.allowed.Store(false)
	waitRevokedTurnSignal(t, f.revoked, "grant expiry discarded authorization supervision")
	// 已观察到撤权后，即使权限恢复，也必须完成原来未确认的停止操作。
	f.allowed.Store(true)
	f.reachable.Store(true)
	waitRevokedTurnSignal(t, f.terminal, "revoked turn was abandoned instead of retrying cancellation")
	if f.cancelCalls.Load() != 2 {
		t.Fatalf("cancel calls=%d, want retry after the first cancellation failed", f.cancelCalls.Load())
	}
}

func waitRevokedTurnSignal(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(4 * time.Second):
		t.Fatal(message)
	}
}
