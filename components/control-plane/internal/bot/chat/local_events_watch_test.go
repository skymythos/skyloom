package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 原始 backlog 和断页继续使用数字 cursor；后续只用长 wait，不再每300ms读事件日志。
func TestLocalEventsSubscriptionUsesWatchAndCancelsWithoutCursorGap(t *testing.T) {
	pg, _, workspace, user := newPostgresFixture(t, "local-event-watch")
	var reads atomic.Int32
	requests := make(chan api.Request, 2)
	transport := localTransportFunc(func(ctx context.Context, _ string, request api.Request) (api.Response, error) {
		var value any
		switch request.Operation {
		case api.OperationStateSnapshot:
			value = localEventWatchSnapshot(workspace, 7)
		case "locate":
			value = api.Conversation{ID: "conversation", UserID: user, WorkspaceID: workspace, Type: "agent_session"}
		case "events":
			reads.Add(1)
			value = localEventWatchPage(1, 256)
		case api.OperationEventsWatch:
			requests <- request
			if request.AfterCursor == 256 {
				value = localEventWatchPage(257, 128)
			} else {
				<-ctx.Done()
				return api.Response{}, ctx.Err()
			}
		default:
			return api.Response{}, errors.New("unexpected operation")
		}
		data, err := json.Marshal(value)
		return api.Response{Data: data}, err
	})
	repository := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	subscription, err := repository.SubscribeEvents(ctx, user, workspace, "conversation", 0)
	if err != nil || len(subscription.Backlog) != 256 {
		t.Fatalf("initial backlog: %d %v", len(subscription.Backlog), err)
	}
	for cursor := uint64(257); cursor <= 384; cursor++ {
		if event, ok := <-subscription.Events; !ok || event.Cursor != cursor {
			t.Fatalf("cursor gap at %d: %+v open=%v", cursor, event, ok)
		}
	}
	for _, cursor := range []uint64{256, 384} {
		request := <-requests
		if request.AfterCursor != cursor || request.Limit != 256 {
			t.Fatalf("watch changed cursor/limit: %+v", request)
		}
	}
	cancel()
	if _, open := <-subscription.Events; open || reads.Load() != 1 {
		t.Fatalf("cancel did not close or legacy polling remains: open=%v reads=%d", open, reads.Load())
	}
}

func localEventWatchSnapshot(workspace string, generation uint64) api.StateChangeSnapshot {
	return api.StateChangeSnapshot{SourceEpoch: "source", RuntimeGeneration: generation, WorkspaceID: workspace, Versions: []api.StateChangeVersion{
		{Topic: "chat.projects"}, {Topic: "chat.conversations"}, {Topic: "chat.threads"}, {Topic: "chat.roles"},
	}}
}

func localEventWatchPage(first uint64, count int) []api.Event {
	page := make([]api.Event, count)
	for index := range count {
		page[index] = api.Event{Cursor: first + uint64(index), Sequence: first + uint64(index), TurnID: "turn", Type: "agent.acp", Data: json.RawMessage(`{"kind":"message","text":"token"}`)}
	}
	return page
}
