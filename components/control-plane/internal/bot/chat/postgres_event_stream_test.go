package workspaceagent_test

import (
	"context"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
)

// 600 条持久正文跨越多个 256 条页；通知仅唤醒，不替代 cursor 的完整重放。
// 首次快照后的新增第 602 条也必须到达，不能因分页或合并唤醒丢失。
func TestPostgresEventStreamPagesDurableHistory(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "paged-events")
	if err := notification.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	notifications, err := notification.NewService(pool, notification.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = notifications.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(notifications.Close)
	repository.SetEventWake(notifications.SubscribeWake)
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "完整重放", IdempotencyKey: "paged-events", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) SELECT $1,seq,'turn.running','{}',now() FROM generate_series(2,601) seq`, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	sub, err := repository.SubscribeEvents(ctx, userID, workspaceID, accepted.Conversation.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sub.Backlog) != 256 {
		t.Fatalf("unbounded backlog: %d", len(sub.Backlog))
	}
	last := sub.Backlog[len(sub.Backlog)-1]
	for expected := uint64(257); expected <= 601; expected++ {
		select {
		case event, ok := <-sub.Events:
			if !ok || event.Sequence != expected || event.Cursor <= last.Cursor {
				t.Fatalf("lost or reordered event: expected=%d got=%+v", expected, event)
			}
			last = event
		case <-ctx.Done():
			t.Fatal("history page stalled")
		}
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) VALUES($1,602,'turn.running','{}',now())`, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-sub.Events:
		if event.Sequence != 602 || event.Cursor <= last.Cursor {
			t.Fatal(event)
		}
	case <-ctx.Done():
		t.Fatal("follow after replay stalled")
	}
}
