package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type localEventsRPCFunc func(context.Context, *api.Request) (*api.Response, error)

func (f localEventsRPCFunc) Call(ctx context.Context, request *api.Request) (*api.Response, error) {
	return f(ctx, request)
}

type localEventsProtocolFixture struct {
	workspace, owner, unsupported string
	generation                    atomic.Uint64
	modern                        atomic.Bool
	reads, watches, probes        atomic.Int32
}

func (f *localEventsProtocolFixture) call(ctx context.Context, request *api.Request) (*api.Response, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if len(md.Get("x-fusion-user-id")) != 1 || md.Get("x-fusion-user-id")[0] != f.owner || len(md.Get("x-fusion-runtime-generation")) != 1 || md.Get("x-fusion-runtime-generation")[0] != strconv.FormatUint(f.generation.Load(), 10) {
		return nil, status.Error(codes.PermissionDenied, "owner or generation mismatch")
	}
	var value any
	switch request.Operation {
	case "locate":
		value = api.Conversation{ID: "conversation", UserID: f.owner, WorkspaceID: f.workspace, Type: "agent_session"}
	case api.OperationStateSnapshot:
		f.probes.Add(1)
		if !f.modern.Load() {
			return &api.Response{Error: f.unsupported}, nil
		}
		value = localEventWatchSnapshot(f.workspace, f.generation.Load())
	case "events":
		f.reads.Add(1)
		value = []api.Event{}
		if !f.modern.Load() && request.AfterCursor < 3 {
			value = localEventWatchPage(request.AfterCursor+1, 1)
		}
	case api.OperationEventsWatch:
		f.watches.Add(1)
		if request.AfterCursor >= 4 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		value = localEventWatchPage(request.AfterCursor+1, 1)
	default:
		return &api.Response{Error: "invalid"}, nil
	}
	data, err := json.Marshal(value)
	return &api.Response{Data: data}, err
}

func localEventsProtocolTransport(t *testing.T, fixture *localEventsProtocolFixture) workspaceagent.LocalConversationTransport {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	api.Register(server, localEventsRPCFunc(fixture.call))
	t.Cleanup(server.Stop)
	go func() { _ = server.Serve(listener) }()
	client, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return localTransportFunc(func(ctx context.Context, owner string, request api.Request) (api.Response, error) {
		ctx = metadata.AppendToOutgoingContext(ctx, "x-fusion-user-id", owner, "x-fusion-runtime-generation", strconv.FormatUint(fixture.generation.Load(), 10))
		return api.Call(ctx, client, request)
	})
}

// 冻结旧镜像未知 operation 返回 invalid/unsupported；保留原正文协议，重连新代次重新握手。
func TestLocalEventsLegacyProtocolContinuesAndReconnectRenegotiates(t *testing.T) {
	for _, unsupported := range []string{"invalid", "unsupported"} {
		t.Run(unsupported, func(t *testing.T) {
			pg, _, workspace, owner := newPostgresFixture(t, "local-legacy-events")
			fixture := &localEventsProtocolFixture{workspace: workspace, owner: owner, unsupported: unsupported}
			fixture.generation.Store(7)
			repository := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: localEventsProtocolTransport(t, fixture)})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			subscription, err := repository.SubscribeEvents(ctx, owner, workspace, "conversation", 0)
			if err != nil || len(subscription.Backlog) != 1 || subscription.Backlog[0].Cursor != 1 {
				t.Fatalf("legacy backlog: %+v %v", subscription.Backlog, err)
			}
			for _, cursor := range []uint64{2, 3} {
				if event, ok := <-subscription.Events; !ok || event.Cursor != cursor {
					t.Fatalf("legacy cursor %d missing: %+v open=%v", cursor, event, ok)
				}
			}
			cancel()
			if _, open := <-subscription.Events; open || fixture.reads.Load() < 3 || fixture.watches.Load() != 0 || fixture.probes.Load() != 1 {
				t.Fatalf("legacy calls: open=%v reads=%d watch=%d probe=%d", open, fixture.reads.Load(), fixture.watches.Load(), fixture.probes.Load())
			}
			legacyReads := fixture.reads.Load()
			fixture.modern.Store(true)
			fixture.generation.Store(8)
			nextCtx, nextCancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer nextCancel()
			next, err := repository.SubscribeEvents(nextCtx, owner, workspace, "conversation", 3)
			if err != nil {
				t.Fatal(err)
			}
			if event, ok := <-next.Events; !ok || event.Cursor != 4 {
				t.Fatalf("new generation cursor missing: %+v %v", event, ok)
			}
			nextCancel()
			if _, open := <-next.Events; open || fixture.reads.Load() != legacyReads+1 || fixture.probes.Load() != 2 || fixture.watches.Load() == 0 {
				t.Fatalf("new runtime did not renegotiate: open=%v reads=%d probe=%d watch=%d", open, fixture.reads.Load(), fixture.probes.Load(), fixture.watches.Load())
			}
		})
	}
}

func TestLocalEventsCapabilityFailuresNeverFallBackToPolling(t *testing.T) {
	pg, _, workspace, owner := newPostgresFixture(t, "local-event-capability-errors")
	for _, scenario := range []string{"network", "forbidden", "not_found", "malformed"} {
		t.Run(scenario, func(t *testing.T) {
			var reads atomic.Int32
			transport := localTransportFunc(func(_ context.Context, _ string, request api.Request) (api.Response, error) {
				if request.Operation == "locate" {
					value, _ := json.Marshal(api.Conversation{ID: "conversation", UserID: owner, WorkspaceID: workspace, Type: "agent_session"})
					return api.Response{Data: value}, nil
				}
				if request.Operation != api.OperationStateSnapshot {
					reads.Add(1)
				}
				if scenario == "network" {
					return api.Response{}, errors.New("network failed")
				}
				if scenario == "malformed" {
					return api.Response{Data: json.RawMessage(`{}`)}, nil
				}
				return api.Response{Error: scenario}, nil
			})
			repository := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport})
			if _, err := repository.SubscribeEvents(t.Context(), owner, workspace, "conversation", 0); err == nil || reads.Load() != 0 {
				t.Fatalf("capability failure entered legacy polling: %v reads=%d", err, reads.Load())
			}
		})
	}
}
