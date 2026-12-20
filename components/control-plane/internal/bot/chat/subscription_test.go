package workspaceagent_test

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	"testing"
	"time"
)

func TestServiceSubscribeEventsReplaysOnlyOwnedConversationAndStreamsIncrementalEvents(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID:                  "workspace-a",
		UserID:                       "user-a",
		Text:                         "分析当前任务",
		IdempotencyKey:               "subscribe-accept",
		PersonalMemorySnapshotID:     "personal-snapshot-1",
		PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.SubscribeEvents(t.Context(), "user-b", "workspace-a", accepted.Conversation.ID, 0); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("cross-user SubscribeEvents() error = %v, want %v", err, workspaceagent.ErrNotFound)
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	subscription, err := service.SubscribeEvents(ctx, "user-a", "workspace-a", accepted.Conversation.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(subscription.Backlog) != 1 || subscription.Backlog[0].Type != workspaceagent.EventTurnAccepted || subscription.Backlog[0].Cursor == 0 {
		t.Fatalf("initial backlog = %#v", subscription.Backlog)
	}
	initialCursor := subscription.Backlog[0].Cursor

	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "subscription-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	_, event, err := repository.Apply(t.Context(), lease, workspaceagent.Update{
		Disposition:      workspaceagent.Checkpoint,
		ExpectedRevision: lease.Turn.Revision,
		Event:            workspaceagent.Event{Type: workspaceagent.EventTurnRunning},
	})
	if err != nil {
		t.Fatal(err)
	}
	if event.Cursor <= initialCursor {
		t.Fatalf("incremental cursor = %d, initial cursor = %d", event.Cursor, initialCursor)
	}
	select {
	case received := <-subscription.Events:
		if received.Cursor != event.Cursor || received.TurnID != accepted.Turn.ID || received.Sequence != 2 || received.Type != workspaceagent.EventTurnRunning {
			t.Fatalf("streamed event = %#v, want %#v", received, event)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for incremental workspace agent event")
	}
}

func TestServiceSubscribeEventsReplaysAfterStableConversationCursor(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID:                  "workspace-a",
		UserID:                       "user-a",
		Text:                         "执行一次查询",
		IdempotencyKey:               "subscribe-after-cursor",
		PersonalMemorySnapshotID:     "personal-snapshot-1",
		PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "cursor-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	_, running, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}

	subscription, err := service.SubscribeEvents(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID, running.Cursor-1)
	if err != nil {
		t.Fatal(err)
	}
	if len(subscription.Backlog) != 1 || subscription.Backlog[0].Cursor != running.Cursor || subscription.Backlog[0].Sequence != running.Sequence {
		t.Fatalf("after-cursor backlog = %#v, running = %#v", subscription.Backlog, running)
	}
}
