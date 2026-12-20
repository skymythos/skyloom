package agentconversation

import (
	"fmt"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 两个真实 Thread 的最终正文都很长；父会话只收到独立摘要且保持来源身份，
// 原消息和交付指纹仍覆盖全文，不能用 Summary 替换验收证据。
func TestThreadSummaryReceiptsPreserveFullDeliveryAndSource(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	expected := map[string]string{}
	for index := range 2 {
		name := fmt.Sprintf("summary-%d", index)
		q := threadCreateRequest(project, parent, name)
		q.TurnID = source.ID
		thread := createThreadFixture(t, store, q)
		input := threadAcceptance(t, store, thread, name)
		input.ThreadSourceTurnID = source.ID
		accepted, _, err := store.Accept(t.Context(), input, name)
		if err != nil {
			t.Fatal(err)
		}
		if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID); err != nil {
			t.Fatal(err)
		}
		summary := fmt.Sprintf("结论 %d：可行，尚未合入；请选择下一步。", index)
		full := "## Summary\n" + summary + "\n\n## Details\n" + strings.Repeat("完整证据", 2000)
		event := native.Event{Sequence: 1, Kind: "completed", Text: full}
		for range 2 {
			if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID, event); err != nil {
				t.Fatal(err)
			}
		}
		verifyThreadSummaryDelivery(t, store, thread, accepted.Turn.ID, full)
		expected[thread.ID] = summary
	}
	if err := store.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "等待回执"}); err != nil {
		t.Fatal(err)
	}
	verifyThreadSummaryPending(t, store, source.ID, expected)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store.root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	verifyThreadSummaryPending(t, reopened, source.ID, expected)
}

func verifyThreadSummaryDelivery(t *testing.T, store *Store, thread api.Thread, turn, full string) {
	t.Helper()
	detail, err := store.Detail(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, message := range detail.Messages {
		found = found || message.ID == turn+"-reply" && message.Text == full
	}
	delivery, err := threadDelivery(t.Context(), store.db, thread, "")
	if !found || err != nil || delivery.OutputDigest != digest(full) || delivery.OutputRef != "message:"+turn+"-reply" {
		t.Fatalf("full delivery lost: found=%v delivery=%+v err=%v", found, delivery, err)
	}
}

func verifyThreadSummaryPending(t *testing.T, store *Store, source string, expected map[string]string) {
	t.Helper()
	pending, err := store.PendingCollaboration(t.Context())
	if err != nil || len(pending) != 1 || len(pending[0].Receipts) != len(expected) {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	seen := map[string]bool{}
	for _, receipt := range pending[0].Receipts {
		if receipt.Kind != "project_thread" || receipt.SourceTurnID != source || receipt.Status != "ready" || receipt.Text != expected[receipt.SessionID] || seen[receipt.SessionID] {
			t.Fatalf("summary identity or content changed: %+v", receipt)
		}
		seen[receipt.SessionID] = true
	}
}
