package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmodel"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type conversationRPCFunc func(context.Context, *api.Request) (*api.Response, error)

func (f conversationRPCFunc) Call(ctx context.Context, q *api.Request) (*api.Response, error) {
	return f(ctx, q)
}

func TestLearningPendingUsesOwnerAuthorizationWithoutWorkspace(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	t.Cleanup(rpc.Stop)
	var calls atomic.Int32
	api.Register(rpc, conversationRPCFunc(func(ctx context.Context, q *api.Request) (*api.Response, error) {
		calls.Add(1)
		md, _ := metadata.FromIncomingContext(ctx)
		if owner, generation := md.Get("x-fusion-user-id"), md.Get("x-fusion-runtime-generation"); len(owner) != 1 || owner[0] != "user-1" || len(generation) != 1 || generation[0] != "7" {
			t.Error("learning request lost its owner or runtime generation fence")
		}
		if (q.Operation != "learning.pending" && q.Operation != api.OperationObservabilityPending) || q.WorkspaceID != "" {
			t.Error("unexpected request reached the owner runtime")
		}
		return &api.Response{Data: json.RawMessage(`[]`)}, nil
	}))
	go rpc.Serve(listener)
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, owner, operation string
		denied                 bool
	}{
		{name: "owner pending references", owner: "user-1", operation: "learning.pending"},
		{name: "owner statistics references", owner: "user-1", operation: api.OperationObservabilityPending},
		{name: "statistics owner mismatch", owner: "another-user", operation: api.OperationObservabilityPending, denied: true},
		{name: "statistics acknowledgement requires workspace", owner: "user-1", operation: api.OperationObservabilityAck, denied: true},
		{name: "owner mismatch", owner: "another-user", operation: "learning.pending", denied: true},
		{name: "ordinary operation requires workspace", owner: "user-1", operation: "get", denied: true},
		{name: "learning text requires workspace", owner: "user-1", operation: "learning.text", denied: true},
		{name: "learning acknowledgement requires workspace", owner: "user-1", operation: "learning.complete", denied: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) {
				p := memberPrincipal()
				p.SubjectID = test.owner
				return p, nil
			})
			before := calls.Load()
			reply, err := client.CallAgentConversation(t.Context(), "user-1", api.Request{Operation: test.operation})
			if test.denied {
				if !errors.Is(err, ErrForbidden) || calls.Load() != before {
					t.Fatalf("request must be rejected before RPC: err=%v calls=%d", err, calls.Load()-before)
				}
				return
			}
			if err != nil || reply.Error != "" || string(reply.Data) != "[]" || calls.Load() != before+1 {
				t.Fatalf("owner pending request failed: err=%v reply=%+v calls=%d", err, reply, calls.Load()-before)
			}
		})
	}
}

func TestLocalConversationGrantSurvivesRPCDisconnectAndClosesOnTerminal(t *testing.T) {
	for _, test := range []struct {
		name               string
		revoke, missingCLI bool
	}{
		{name: "terminal"},
		{name: "revoked", revoke: true},
		{name: "authorization required", missingCLI: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var modelClosed, cliClosed, terminal, allowed, canceled atomic.Bool
			allowed.Store(true)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			rpc := grpc.NewServer()
			defer rpc.Stop()
			api.Register(rpc, conversationRPCFunc(func(ctx context.Context, q *api.Request) (*api.Response, error) {
				md, _ := metadata.FromIncomingContext(ctx)
				if md.Get("x-fusion-user-id")[0] != "user-1" || md.Get("x-fusion-runtime-generation")[0] != "7" {
					t.Error("scope changed")
				}
				var data any
				switch q.Operation {
				case "accept":
					if q.Native.Model.APIKey != "upstream-secret" || q.Native.Model.BaseURL != "https://gateway.example/v1" || q.Native.RuntimeGeneration != 7 {
						t.Error("direct Gateway configuration missing")
					}
					if test.missingCLI {
						if len(q.Native.LarkCLI) != 0 || !strings.Contains(q.Native.Context, "[前往授权](/w/workspace-1/connectors?type=enterprise)") {
							t.Error("missing CLI must offer authorization without a client lease")
						}
					} else if len(q.Native.LarkCLI) != 1 || q.Native.LarkCLI[0].Token != "trusted-cli-lease" {
						t.Error("CLI lease was not replaced with trusted preparation")
					}
					data = api.Acceptance{Turn: api.Turn{ID: "turn-1"}}
				case "get", api.OperationConversationState:
					state := "running"
					if terminal.Load() {
						state = "succeeded"
					}
					data = api.Detail{Turns: []api.Turn{{ID: "turn-1", Status: state, Revision: 5}}}
				case "cancel":
					canceled.Store(true)
					data = map[string]any{"turn": api.Turn{ID: "turn-1", Status: "canceled"}}
				default:
					t.Errorf("unexpected operation %s", q.Operation)
				}
				b, _ := json.Marshal(data)
				return &api.Response{Data: b}, nil
			}))
			go rpc.Serve(listener)
			service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
				return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
			}, AgentSessionModels: agentModelBridgeFunc(func(ctx context.Context, ws, conv, turn string, model native.Model) (native.Model, func(), error) {
				if model.APIKey != "upstream-secret" {
					t.Error("wrong model")
				}
				prepared, closeModel, err := (sessionmodel.Direct{}).Open(ctx, ws, conv, turn, model)
				return prepared, func() { closeModel(); modelClosed.Store(true) }, err
			})})
			if err != nil {
				t.Fatal(err)
			}
			client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
			client.LarkCLI = func(context.Context, iam.Principal, native.RunRequest, api.Accept) ([]native.LarkCLIConnection, func(), error) {
				if test.missingCLI {
					return nil, func() { cliClosed.Store(true) }, nil
				}
				return []native.LarkCLIConnection{{Token: "trusted-cli-lease"}}, func() { cliClosed.Store(true) }, nil
			}
			client.Authorize = func(context.Context, iam.Principal, string, string, string) error {
				if !allowed.Load() {
					return ErrForbidden
				}
				return nil
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reply, err := client.CallAgentConversation(ctx, "user-1", api.Request{Operation: "accept", WorkspaceID: "workspace-1", Accept: &api.Accept{}, Native: &native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", TimeoutSeconds: 0, LarkCLI: []native.LarkCLIConnection{{Token: "untrusted-client-lease"}}, Model: native.Model{APIKey: "upstream-secret", BaseURL: "https://gateway.example/v1", Protocol: "openai-responses", ModelID: "frozen-model"}}})
			if err != nil || reply.Error != "" {
				t.Fatalf("start %v %+v", err, reply)
			}
			cancel()
			if modelClosed.Load() || cliClosed.Load() {
				t.Fatal("model grant closed at HTTP acceptance")
			}
			if test.revoke {
				allowed.Store(false)
			} else {
				terminal.Store(true)
			}
			pollTicker := time.NewTicker(10 * time.Millisecond)
			deadline := time.NewTimer(4 * time.Second)
			for !modelClosed.Load() || !cliClosed.Load() || (test.revoke && !canceled.Load()) {
				select {
				case <-deadline.C:
					pollTicker.Stop()
					deadline.Stop()
					goto checkRevoke
				case <-pollTicker.C:
				}
			}
			pollTicker.Stop()
			deadline.Stop()
		checkRevoke:
			if !modelClosed.Load() || !cliClosed.Load() {
				t.Fatal("grant leaked")
			}
			if test.revoke && !canceled.Load() {
				t.Fatal("revoked execution not canceled")
			}
		})
	}
}

func TestLocalConversationGrantClosesWhenAcceptResponseLostAndGetUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	var shutdown atomic.Bool
	var once sync.Once
	absent := make(chan struct{})
	defer shutdownConversationMonitorFixture(rpc, &shutdown, absent, true)
	var getCalls atomic.Int32
	api.Register(rpc, conversationRPCFunc(func(_ context.Context, q *api.Request) (*api.Response, error) {
		if shutdown.Load() {
			once.Do(func() { close(absent) })
			return &api.Response{Error: "not_found"}, nil
		}
		if q.Operation == "get" || q.Operation == api.OperationConversationState {
			getCalls.Add(1)
		}
		return nil, status.Error(codes.Unavailable, "runner response unavailable")
	}))
	go func() { _ = rpc.Serve(listener) }()
	var modelClosed, cliClosed atomic.Bool
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
	}, AgentSessionModels: agentModelBridgeFunc(func(ctx context.Context, ws, conv, turn string, model native.Model) (native.Model, func(), error) {
		prepared, closeModel, err := (sessionmodel.Direct{}).Open(ctx, ws, conv, turn, model)
		return prepared, func() { closeModel(); modelClosed.Store(true) }, err
	})})
	if err != nil {
		t.Fatal(err)
	}
	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
	client.lifetimeLimit = 1300 * time.Millisecond
	client.LarkCLI = func(ctx context.Context, _ iam.Principal, _ native.RunRequest, _ api.Accept) ([]native.LarkCLIConnection, func(), error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 1400*time.Millisecond {
			t.Error("detached lease lifetime was not bounded from creation")
		}
		return []native.LarkCLIConnection{{Token: "trusted-cli-lease"}}, func() { cliClosed.Store(true) }, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	_, err = client.CallAgentConversation(ctx, "user-1", api.Request{Operation: "accept", WorkspaceID: "workspace-1", Accept: &api.Accept{}, Native: &native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", TimeoutSeconds: 1, Model: native.Model{APIKey: "upstream-secret", BaseURL: "https://gateway.example/v1", Protocol: "openai-responses", ModelID: "frozen-model"}}})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("lost acceptance response: %v", err)
	}
	cancel()
	if modelClosed.Load() || cliClosed.Load() {
		t.Fatal("HTTP cancellation prematurely closed detached grants")
	}
	pollTicker := time.NewTicker(10 * time.Millisecond)
	defer pollTicker.Stop()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for !modelClosed.Load() || !cliClosed.Load() {
		select {
		case <-deadline.C:
			goto done
		case <-pollTicker.C:
		}
	}
done:
	if !modelClosed.Load() || !cliClosed.Load() || getCalls.Load() == 0 {
		t.Fatalf("unreconciled acceptance leaked grants: model=%t CLI=%t get=%d", modelClosed.Load(), cliClosed.Load(), getCalls.Load())
	}
}

func TestCallAgentConversationPropagatesInvalidRuntimeTool(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	t.Cleanup(rpc.Stop)
	api.Register(rpc, conversationRPCFunc(func(context.Context, *api.Request) (*api.Response, error) {
		t.Fatal("RPC must not be called when capability assembly fails")
		return nil, nil
	}))
	go func() { _ = rpc.Serve(listener) }()

	service, err := New(Config{
		ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
			return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
		},
		AgentSessionModels: agentModelBridgeFunc(func(ctx context.Context, ws, conv, turn string, model native.Model) (native.Model, func(), error) {
			return (sessionmodel.Direct{}).Open(ctx, ws, conv, turn, model)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
	client.Capabilities = func(context.Context, iam.Principal, native.RunRequest, api.Accept) ([]native.MCPServer, string, func(), error) {
		return nil, "", nil, agentruntime.ErrInvalidRuntimeTool
	}
	_, err = client.CallAgentConversation(t.Context(), "user-1", api.Request{
		Operation: "accept", WorkspaceID: "workspace-1", Accept: &api.Accept{},
		Native: &native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", TimeoutSeconds: 1, Model: native.Model{APIKey: "upstream-secret", BaseURL: "https://gateway.example/v1", Protocol: "openai-responses", ModelID: "frozen-model"}},
	})
	if !errors.Is(err, agentruntime.ErrInvalidRuntimeTool) {
		t.Fatalf("expected ErrInvalidRuntimeTool, got %v", err)
	}
}

func TestCallAgentConversationReusesAndEvictsPooledGRPCConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	t.Cleanup(rpc.Stop)
	api.Register(rpc, conversationRPCFunc(func(_ context.Context, _ *api.Request) (*api.Response, error) {
		return &api.Response{Data: json.RawMessage(`[]`)}, nil
	}))
	go func() { _ = rpc.Serve(listener) }()

	addr := listener.Addr().String()
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + addr, Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Close() }()

	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) {
		p := memberPrincipal()
		p.SubjectID = "user-1"
		return p, nil
	})
	for i := range 3 {
		if _, err := client.CallAgentConversation(t.Context(), "user-1", api.Request{Operation: "learning.pending"}); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	pool := service.grpcPool()
	if pool.Len() != 1 {
		t.Fatalf("pool.Len() = %d, want 1 reused connection", pool.Len())
	}
	service.EvictGRPC(addr)
	if pool.Len() != 0 {
		t.Fatalf("pool.Len() after EvictGRPC = %d, want 0", pool.Len())
	}
	if err := service.Close(); err != nil {
		t.Fatalf("service.Close(): %v", err)
	}
}

func BenchmarkCallAgentConversation(b *testing.B) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	rpc := grpc.NewServer()
	b.Cleanup(rpc.Stop)
	api.Register(rpc, conversationRPCFunc(func(_ context.Context, _ *api.Request) (*api.Response, error) {
		return &api.Response{Data: json.RawMessage(`[]`)}, nil
	}))
	go func() { _ = rpc.Serve(listener) }()

	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
	}})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = service.Close() })
	client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) {
		p := memberPrincipal()
		p.SubjectID = "user-1"
		return p, nil
	})
	req := api.Request{Operation: "learning.pending"}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := client.CallAgentConversation(ctx, "user-1", req); err != nil {
			b.Fatal(err)
		}
	}
}

func TestConversationMonitorPrefersConversationStateAndFallsBackToLegacyGet(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "modern_state"
		if legacy {
			name = "legacy_get_fallback"
		}
		t.Run(name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			rpc := grpc.NewServer()
			defer rpc.Stop()
			var stateCalls, getCalls atomic.Int32
			var terminal atomic.Bool
			api.Register(rpc, conversationRPCFunc(func(_ context.Context, q *api.Request) (*api.Response, error) {
				switch q.Operation {
				case "accept":
					b, _ := json.Marshal(api.Acceptance{Turn: api.Turn{ID: "turn-1"}})
					return &api.Response{Data: b}, nil
				case api.OperationConversationState:
					if stateCalls.Add(1) >= 2 && !legacy {
						terminal.Store(true)
					}
					if legacy {
						return &api.Response{Error: "invalid"}, nil
					}
					status := "running"
					if terminal.Load() {
						status = "succeeded"
					}
					b, _ := json.Marshal(api.Detail{Turns: []api.Turn{{ID: "turn-1", Status: status, Revision: 2}}})
					return &api.Response{Data: b}, nil
				case "get":
					if getCalls.Add(1) >= 2 {
						terminal.Store(true)
					}
					status := "running"
					if terminal.Load() {
						status = "succeeded"
					}
					b, _ := json.Marshal(api.Detail{Turns: []api.Turn{{ID: "turn-1", Status: status, Revision: 2}}})
					return &api.Response{Data: b}, nil
				default:
					t.Errorf("unexpected operation %s", q.Operation)
					return &api.Response{Error: "invalid"}, nil
				}
			}))
			go func() { _ = rpc.Serve(listener) }()
			closed := make(chan struct{})
			service, err := New(Config{
				ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
					return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, nil
				},
				AgentSessionModels: agentModelBridgeFunc(func(_ context.Context, _, _, _ string, model native.Model) (native.Model, func(), error) {
					return model, func() { close(closed) }, nil
				}),
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = service.Close() })
			client := service.AgentConversations(func(context.Context, string) (iam.Principal, error) { return memberPrincipal(), nil })
			req := api.Request{
				Operation:   "accept",
				WorkspaceID: "workspace-1",
				Accept:      &api.Accept{},
				Native:      &native.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1"},
			}
			if _, err := client.CallAgentConversation(t.Context(), "user-1", req); err != nil {
				t.Fatal(err)
			}
			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				t.Fatal("monitor did not release grant on terminal state")
			}
			if legacy {
				if stateCalls.Load() != 1 || getCalls.Load() < 2 {
					t.Fatalf("legacy fallback counts: state=%d get=%d", stateCalls.Load(), getCalls.Load())
				}
			} else if stateCalls.Load() < 2 || getCalls.Load() != 0 {
				t.Fatalf("modern monitor counts: state=%d get=%d", stateCalls.Load(), getCalls.Load())
			}
		})
	}
}
