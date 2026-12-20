package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync/atomic"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func reclamationTestRef() RegisteredTurn {
	return RegisteredTurn{RootID: "root", RegistrationID: "registered", Kind: ReclaimThread, OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "child", TurnID: "turn", ParentConversationID: "main", SourceTurnID: "source", TargetKind: "cloud_sandbox", TargetID: "original", Generation: 7}
}

func reclamationTestServer(t *testing.T, ref RegisteredTurn) (RuntimeAccess, *atomic.Value, *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	t.Cleanup(server.Stop)
	mode, calls := &atomic.Value{}, &atomic.Int32{}
	mode.Store("")
	api.Register(server, conversationRPCFunc(func(ctx context.Context, request *api.Request) (*api.Response, error) {
		calls.Add(1)
		md, _ := metadata.FromIncomingContext(ctx)
		if md.Get("x-fusion-user-id")[0] != ref.OwnerUserID || md.Get("x-fusion-runtime-generation")[0] != "7" || request.WorkspaceID != ref.WorkspaceID || request.ConversationID != ref.ConversationID || request.TurnID != ref.TurnID || request.Accept != nil || request.Native != nil {
			t.Error("reclamation changed its fixed execution scope")
		}
		if value := mode.Load().(string); value == "not_found" || value == "forbidden" || value == "conflict" || value == "invalid" {
			return &api.Response{Error: value}, nil
		}
		if mode.Load().(string) == "malformed" {
			return &api.Response{Data: json.RawMessage(`{`)}, nil
		}
		return reclamationTestResponse(request.Operation, ref, mode.Load().(string)), nil
	}))
	go func() { _ = server.Serve(listener) }()
	return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://" + listener.Addr().String(), Generation: 7}}, mode, calls
}

func reclamationTestResponse(operation string, ref RegisteredTurn, mode string) *api.Response {
	var payload any
	switch operation {
	case api.OperationTurnExecutionGet:
		value := api.TurnExecution{UserID: ref.OwnerUserID, WorkspaceID: ref.WorkspaceID, ConversationID: ref.ConversationID, TurnID: ref.TurnID, ThreadID: ref.ConversationID, ParentConversationID: ref.ParentConversationID, ThreadSourceTurnID: ref.SourceTurnID, Status: "canceled", Revision: 4, RuntimeGeneration: 7, Usage: []api.TurnUsage{{Sequence: 1, Kind: "usage", InputTokens: 12}}}
		switch mode {
		case "owner":
			value.UserID = "foreign"
		case "workspace":
			value.WorkspaceID = "foreign"
		case "conversation":
			value.ConversationID = "foreign"
		case "turn":
			value.TurnID = "foreign"
		case "thread":
			value.ThreadID = "foreign"
		case "parent":
			value.ParentConversationID = "foreign"
		case "source":
			value.ThreadSourceTurnID = "foreign"
		case "generation":
			value.RuntimeGeneration++
		}
		payload = value
	case api.OperationTurnWaitStopped:
		value := api.TurnStopped{Stopped: true, WorkspaceID: ref.WorkspaceID, ConversationID: ref.ConversationID, TurnID: ref.TurnID, RuntimeGeneration: 7, Status: "canceled"}
		if mode == "unstopped" {
			value.Stopped = false
		}
		payload = value
	case "cancel":
		payload = struct{}{}
	default:
		return &api.Response{Error: "invalid"}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return &api.Response{Error: "invalid"}
	}
	return &api.Response{Data: data}
}

func TestExecutionReclamationReauthorizesEveryMethodAndKeepsTypedScope(t *testing.T) {
	ref := reclamationTestRef()
	access, _, calls := reclamationTestServer(t, ref)
	var authorized, resolved int
	allowed := true
	port, err := NewExecutionReclaimer(func(_ context.Context, expected RegisteredTurn) (RegisteredTurn, error) {
		authorized++
		if !allowed || expected != ref {
			return RegisteredTurn{}, ErrForbidden
		}
		return ref, nil
	}, func(_ context.Context, binding RegisteredTurn) (RuntimeAccess, error) {
		resolved++
		if binding != ref {
			t.Error("resolver received noncanonical scope")
		}
		return access, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	value, err := port.InspectRegisteredTurn(t.Context(), ref)
	if err != nil || len(value.Usage) != 1 || value.Usage[0].InputTokens != 12 {
		t.Fatal(value, err)
	}
	if err = port.CancelRegisteredTurn(t.Context(), ref, 4); err != nil {
		t.Fatal(err)
	}
	if _, err = port.WaitRegisteredTurnStopped(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	if authorized != 3 || resolved != 3 || calls.Load() != 3 {
		t.Fatal(authorized, resolved, calls.Load())
	}
	allowed = false
	for _, call := range []func() error{
		func() error { _, e := port.InspectRegisteredTurn(t.Context(), ref); return e },
		func() error { return port.CancelRegisteredTurn(t.Context(), ref, 4) },
		func() error { _, e := port.WaitRegisteredTurnStopped(t.Context(), ref); return e },
	} {
		if err = call(); !errors.Is(err, ErrForbidden) {
			t.Fatal(err)
		}
	}
	if authorized != 6 || resolved != 3 || calls.Load() != 3 {
		t.Fatal("authorization was cached", authorized, resolved, calls.Load())
	}
	for _, operation := range []string{"accept", "start", "get", "events", "files.read"} {
		if err = port.request(t.Context(), ref, operation, 0, nil); !errors.Is(err, ErrForbidden) {
			t.Fatal(operation, err)
		}
	}
}

func TestExecutionReclamationRejectsInvalidProofAndBusinessFailures(t *testing.T) {
	ref := reclamationTestRef()
	access, mode, _ := reclamationTestServer(t, ref)
	port, err := NewExecutionReclaimer(func(_ context.Context, expected RegisteredTurn) (RegisteredTurn, error) { return expected, nil }, func(context.Context, RegisteredTurn) (RuntimeAccess, error) { return access, nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range []string{"owner", "workspace", "conversation", "turn", "thread", "parent", "source", "generation", "malformed", "not_found", "forbidden", "conflict", "invalid"} {
		mode.Store(failure)
		if _, err = port.InspectRegisteredTurn(t.Context(), ref); err == nil {
			t.Fatal("accepted unverifiable observation", failure)
		}
	}
	mode.Store("unstopped")
	if _, err = port.WaitRegisteredTurnStopped(t.Context(), ref); err == nil {
		t.Fatal("unstopped proof was accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = port.InspectRegisteredTurn(ctx, ref); err == nil {
		t.Fatal("canceled transport succeeded")
	}
}

func TestExecutionReclamationRejectsNoncanonicalBindingAndTargetBeforeRPC(t *testing.T) {
	ref := reclamationTestRef()
	identity := func(_ context.Context, expected RegisteredTurn) (RegisteredTurn, error) { return expected, nil }
	resolver := func(context.Context, RegisteredTurn) (RuntimeAccess, error) { return RuntimeAccess{}, ErrUnavailable }
	if _, err := NewExecutionReclaimer(nil, resolver); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := NewExecutionReclaimer(identity, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	for _, failure := range []string{"canonical", "zero-generation", "resolve", "generation", "url", "scheme", "userinfo", "query", "path"} {
		t.Run(failure, func(t *testing.T) {
			canonical := ref
			if failure == "canonical" {
				canonical.OwnerUserID = "foreign"
			}
			if failure == "zero-generation" {
				canonical.Generation, ref.Generation = 0, 0
				defer func() { ref.Generation = 7 }()
			}
			port, err := NewExecutionReclaimer(func(context.Context, RegisteredTurn) (RegisteredTurn, error) { return canonical, nil }, func(context.Context, RegisteredTurn) (RuntimeAccess, error) {
				if failure == "resolve" {
					return RuntimeAccess{}, ErrUnavailable
				}
				access := RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://127.0.0.1:1", Generation: 7}}
				switch failure {
				case "generation":
					access.Generation++
				case "url":
					access.BaseURL = ":bad"
				case "scheme":
					access.BaseURL = "file://host"
				case "userinfo":
					access.BaseURL = "http://user@host"
				case "query":
					access.BaseURL = "http://host?extra=yes"
				case "path":
					access.BaseURL = "http://host/elsewhere"
				}
				return access, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = port.InspectRegisteredTurn(t.Context(), ref); err == nil {
				t.Fatal("invalid capability reached runtime", failure)
			}
		})
	}
	if security, err := reclamationTransportSecurity("https"); err != nil || security == nil {
		t.Fatal(security, err)
	}
}
