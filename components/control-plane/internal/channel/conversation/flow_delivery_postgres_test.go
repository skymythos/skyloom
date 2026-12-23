package conversation_test

import (
	"context"
	"errors"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	"testing"
	"time"
)

// 一个 Run 的群消息发件箱行按 Run ID 读取：入队后是 queued，确认发送后是 delivered，
// 重试用尽后是 dead_letter 并带原因；没有入队、工作区不符或参数为空时不返回行。
func TestPostgresFlowCompletionOutboxFollowsTheDeliveryLifecycle(t *testing.T) {
	repository, _, pool, workspaceID, _ := newPostgresLarkFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	chatID := "oc-delivery-" + workspaceID
	binding := conversation.ChatBinding{Provider: "lark", TenantID: "tenant-it", ExternalChatID: chatID, ChatType: conversation.ChatTypeGroup, WorkspaceID: workspaceID, Enabled: true, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := repository.PutChatBinding(t.Context(), binding, 0); err != nil {
		t.Fatal(err)
	}
	application, err := conversation.NewApplication(repository, testResolver{principals: map[string]conversation.Principal{}}, &testSubmitter{turns: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	locator := conversation.ChatLocator{Provider: "lark", TenantID: "tenant-it", ExternalChatID: chatID}
	runIDs := []string{"automation-" + workspaceID + "-sent", "automation-" + workspaceID + "-dead"}
	t.Cleanup(func() {
		for _, runID := range runIDs {
			_, _ = pool.Exec(context.Background(), `DELETE FROM lark_channel_outbox WHERE dedupe_key=$1`, conversation.FlowCompletionDedupeKey(locator, runID))
		}
	})

	if _, err = repository.FlowCompletionOutbox(t.Context(), workspaceID, runIDs[0]); !isNotFound(err) {
		t.Fatalf("a Run without an outbox row must be not found: %v", err)
	}
	for _, runID := range runIDs {
		if _, err = application.EnqueueFlowCompletion(t.Context(), locator, workspaceID, runID, "done"); err != nil {
			t.Fatal(err)
		}
	}
	queued, err := repository.FlowCompletionOutbox(t.Context(), workspaceID, runIDs[0])
	if err != nil || queued.State != conversation.OutboxQueued || queued.Attempts != 0 {
		t.Fatalf("queued=%#v err=%v", queued, err)
	}
	if _, err = repository.FlowCompletionOutbox(t.Context(), workspaceID+"-other", runIDs[0]); !isNotFound(err) {
		t.Fatalf("another workspace must not read the row: %v", err)
	}
	for _, args := range [][2]string{{"", runIDs[0]}, {workspaceID, " "}} {
		if _, err = repository.FlowCompletionOutbox(t.Context(), args[0], args[1]); err == nil || isNotFound(err) {
			t.Fatalf("empty arguments must be invalid: %v", err)
		}
	}

	claimed, err := repository.ClaimChannelOutbox(t.Context(), "worker", time.Now().UTC().Add(time.Second), time.Minute, 50, "lark", "tenant-it")
	if err != nil {
		t.Fatal(err)
	}
	leases := map[string]conversation.Outbox{}
	for _, item := range claimed {
		leases[item.DedupeKey] = item
	}
	sent, dead := leases[conversation.FlowCompletionDedupeKey(locator, runIDs[0])], leases[conversation.FlowCompletionDedupeKey(locator, runIDs[1])]
	if sent.ID == "" || dead.ID == "" {
		t.Fatalf("both rows must be claimed: %#v", claimed)
	}
	if err = repository.MarkOutboxDelivered(t.Context(), sent.ID, "worker", sent.LeaseToken, now); err != nil {
		t.Fatal(err)
	}
	if err = repository.RetryOutbox(t.Context(), dead.ID, "worker", dead.LeaseToken, now, "delivery failed: forbidden", 1); err != nil {
		t.Fatal(err)
	}
	delivered, err := repository.FlowCompletionOutbox(t.Context(), workspaceID, runIDs[0])
	if err != nil || delivered.State != conversation.OutboxDelivered || delivered.Attempts != 1 {
		t.Fatalf("delivered=%#v err=%v", delivered, err)
	}
	failed, err := repository.FlowCompletionOutbox(t.Context(), workspaceID, runIDs[1])
	if err != nil || failed.State != conversation.OutboxDeadLetter || failed.LastError != "delivery failed: forbidden" {
		t.Fatalf("failed=%#v err=%v", failed, err)
	}
}

func isNotFound(err error) bool { return errors.Is(err, conversation.ErrNotFound) }
