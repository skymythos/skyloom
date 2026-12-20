package workspaceagent_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type onlineHistoryQueryTrace struct {
	queries, messageReads, boundedEventReads atomic.Int64
}

func (trace *onlineHistoryQueryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	trace.queries.Add(1)
	if strings.Contains(data.SQL, "workspace_chat_messages") {
		trace.messageReads.Add(1)
	}
	if strings.Contains(data.SQL, "ORDER BY e.event_id LIMIT") {
		trace.boundedEventReads.Add(1)
	}
	return ctx
}

func (*onlineHistoryQueryTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func tracedOnlineHistoryRepository(t *testing.T, original *workspaceagent.PostgresRepository) (*workspaceagent.PostgresRepository, *onlineHistoryQueryTrace) {
	t.Helper()
	trace := &onlineHistoryQueryTrace{}
	config := original.PoolForTest().Config()
	config.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	return repository, trace
}

func TestOnlineHistoryHostedLocalEventRouteKeepsSnapshotAndAuthority(t *testing.T) {
	f := newHostedHistoryFixture(t, 5)
	other, err := f.service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{UserID: f.user, WorkspaceID: f.workspace, ConversationID: f.accepted.Conversation.ID, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "queued", IdempotencyKey: "second-turn", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	appendHostedHistoryEvent(t, f, 100, workspaceagent.EventAgentACP, map[string]any{"kind": "message", "text": "before snapshot"})
	snapshot := f.page(t, api.HistoryQuery{}).History.SnapshotCursor
	appendHostedHistoryEvent(t, f, 101, workspaceagent.EventAgentACP, map[string]any{"kind": "message", "text": "after snapshot"})
	repository, trace := tracedOnlineHistoryRepository(t, f.repository)
	rpcCalls := 0
	local := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: repository, Transport: localTransportFunc(func(_ context.Context, _ string, request api.Request) (api.Response, error) {
		rpcCalls++
		if request.Operation != "locate" {
			t.Fatalf("hosted history fell back to Runner: %s", request.Operation)
		}
		return api.Response{Error: "not_found"}, nil
	})})
	query := api.EventHistoryQuery{ThroughCursor: snapshot, Limit: 1, TurnIDs: []string{f.accepted.Turn.ID}}
	seen := map[uint64]bool{}
	for {
		page, err := local.GetConversationEventHistory(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query)
		if err != nil || page.ThroughCursor != snapshot || len(page.Events) != 1 {
			t.Fatalf("hosted route lost bounded snapshot: %+v %v", page, err)
		}
		for _, event := range page.Events {
			if event.TurnID != f.accepted.Turn.ID || event.Cursor > snapshot || seen[event.Cursor] {
				t.Fatalf("foreign/repeated/late event: %+v", event)
			}
			seen[event.Cursor] = true
		}
		if !page.HasMore {
			if page.NextCursor != nil {
				t.Fatal("terminal history page retained continuation")
			}
			break
		}
		if page.NextCursor == nil || *page.NextCursor <= query.AfterCursor {
			t.Fatal("history cursor did not advance")
		}
		query.AfterCursor = *page.NextCursor
	}
	if len(seen) != 2 || rpcCalls != 0 || trace.messageReads.Load() != 0 || trace.boundedEventReads.Load() != 2 {
		t.Fatalf("event endpoint used full detail: events=%d RPC=%d messageReads=%d eventPages=%d", len(seen), rpcCalls, trace.messageReads.Load(), trace.boundedEventReads.Load())
	}
	query.TurnIDs, query.AfterCursor = []string{other.Turn.ID}, snapshot
	page, err := local.GetConversationEventHistory(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query)
	if err != nil || page.Events == nil || len(page.Events) != 0 || page.HasMore || page.NextCursor != nil || page.ThroughCursor != snapshot {
		t.Fatalf("empty hosted event page changed: %+v %v", page, err)
	}
	for _, scope := range []struct{ owner, workspace string }{{"00000000-0000-4000-8000-000000000999", f.workspace}, {f.user, "foreign-workspace"}} {
		if _, err := local.GetConversationEventHistory(t.Context(), scope.owner, scope.workspace, f.accepted.Conversation.ID, query); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("foreign history became visible: %+v %v", scope, err)
		}
		if _, err := repository.GetConversationEventHistory(t.Context(), scope.owner, scope.workspace, f.accepted.Conversation.ID, query); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("direct hosted event API bypassed scope: %+v %v", scope, err)
		}
	}
	if trace.messageReads.Load() != 0 {
		t.Fatal("history boundary check read full message history")
	}
}

func TestOnlineHistoryPostgresRejectsInvalidEventRangesBeforeSQL(t *testing.T) {
	f := newHostedHistoryFixture(t, 0)
	repository, trace := tracedOnlineHistoryRepository(t, f.repository)
	for _, query := range []api.EventHistoryQuery{
		{AfterCursor: math.MaxUint64, ThroughCursor: 1},
		{AfterCursor: 2, ThroughCursor: 1},
		{ThroughCursor: 1, Limit: 257},
		{ThroughCursor: 1, TurnIDs: []string{}},
		{ThroughCursor: 1, TurnIDs: []string{"turn", "turn"}},
	} {
		if _, err := repository.GetConversationEventHistory(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("invalid API event range accepted: %+v %v", query, err)
		}
	}
	if trace.queries.Load() != 0 {
		t.Fatal("invalid API range reached database")
	}
	// A future snapshot is a conflict, while a reversed range above is invalid.
	if _, err := repository.GetConversationEventHistory(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, api.EventHistoryQuery{ThroughCursor: math.MaxUint64}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("future unsigned cursor did not preserve API conflict: %v", err)
	}
}
