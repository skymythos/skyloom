package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestSlackGroupProgressHandsOffEvenBeforeExecutionReceipt(t *testing.T) {
	t.Parallel()
	f, b, c, sender := groupProgressProviderFixture(t, "slack", true)
	projectGroupCard(t, f)
	if err := b.deliverPending(t.Context(), c, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != 1 {
		t.Fatalf("progress=%+v", sender.replies)
	}
	first := sender.replies[0]
	if !first.Streaming || first.ChatType != imgateway.ChatTypeGroup || first.ReplyTo != "original-message" {
		t.Fatalf("progress changed Slack audience: %+v", first)
	}
	if _, err := b.progress.store.pool.Exec(t.Context(), `UPDATE fusion_group_execution_cards SET lease_token='active',lease_until=now()+interval '30 seconds'`); err != nil {
		t.Fatal(err)
	}
	f.chats.detail.Turns[0].Status = chat.TurnSucceeded
	f.chats.detail.Messages = []chat.Message{{TurnID: "actual-turn", Role: "assistant", Text: "Slack 最终答复"}}
	projectGroupCard(t, f)
	// outbox 已可见但执行端尚未记录结果，最终答复必须等进度退出。
	if _, err := b.progress.store.pool.Exec(t.Context(), `UPDATE fusion_group_executions SET reply_message_id=''`); err != nil {
		t.Fatal(err)
	}
	if err := b.deliverPending(t.Context(), c, sender); err != nil || len(sender.replies) != 1 {
		t.Fatalf("final overtook progress: %v %#v", err, sender.replies)
	}
	if _, err := b.progress.store.pool.Exec(t.Context(), `UPDATE fusion_group_execution_cards SET lease_token='',lease_until=NULL`); err != nil {
		t.Fatal(err)
	}
	if err := b.deliverPending(t.Context(), c, sender); err != nil || len(sender.replies) != 2 {
		t.Fatalf("final did not adopt progress: %v %#v", err, sender.replies)
	}
	last := sender.replies[1]
	if last.Streaming || last.ProgressReplyID != first.ID || last.ReplyTo != first.ReplyTo ||
		!strings.Contains(last.Text, "Slack 最终答复") || sender.creates != 1 {
		t.Fatalf("final created competing message: %+v", last)
	}
}

func TestSlackFinalWithoutProgressSealsRoute(t *testing.T) {
	t.Parallel()
	f, b, c, sender := groupProgressProviderFixture(t, "slack", false)
	f.chats.detail.Turns[0].Status = chat.TurnSucceeded
	f.chats.detail.Messages = []chat.Message{{TurnID: "actual-turn", Role: "assistant", Text: "快速答复"}}
	projectGroupCard(t, f)
	b.progressAuthority = func(_ context.Context, invocation groups.Invocation) (iam.Principal, error) {
		if invocation.Source.Provider != "slack" || invocation.OwnerID != f.p.SubjectID {
			t.Fatalf("wrong invocation: %+v", invocation)
		}
		return iam.Principal{}, groups.ErrForbidden
	}
	if err := b.deliverPending(t.Context(), c, sender); !errors.Is(err, groups.ErrForbidden) || len(sender.replies) != 0 {
		t.Fatalf("revoked initiator reached Slack: %v %+v", err, sender.replies)
	}
	b.progressAuthority = nil
	if err := b.deliverPending(t.Context(), c, sender); err != nil || len(sender.replies) != 1 || sender.replies[0].ProgressReplyID != "" || sender.replies[0].Threaded {
		t.Fatalf("ordinary final did not send on group's main timeline: %v %+v", err, sender.replies)
	}
	if _, err := b.progress.store.pool.Exec(t.Context(), `UPDATE fusion_group_executions SET state='accepted',reply_message_id=''`); err != nil {
		t.Fatal(err)
	}
	f.chats.detail.Turns[0].Status = chat.TurnRunning
	f.chats.detail.Events = []chat.Event{{Cursor: 1, TurnID: "actual-turn", Type: chat.EventAgentACP, Data: json.RawMessage(`{"kind":"message","text":"迟到的进度"}`)}}
	projectGroupCard(t, f)
	if err := b.deliverPending(t.Context(), c, sender); err != nil || len(sender.replies) != 1 {
		t.Fatalf("late progress followed final: %v %+v", err, sender.replies)
	}
}

func TestSlackDeliveryForWebInvocationHasNoProgressToAdopt(t *testing.T) {
	t.Parallel()
	f, b, c, sender := groupProgressProviderFixture(t, "slack", false)
	// 等价于从 Web 启动执行后落到群的默认 Slack 渠道。
	if _, err := b.progress.store.pool.Exec(t.Context(), `DELETE FROM fusion_group_invocations WHERE provider='slack'`); err != nil {
		t.Fatal(err)
	}
	f.chats.detail.Turns[0].Status = chat.TurnSucceeded
	f.chats.detail.Messages = []chat.Message{{TurnID: "actual-turn", Role: "assistant", Text: "Web 发起的结果"}}
	projectGroupCard(t, f)
	if err := b.deliverPending(t.Context(), c, sender); err != nil || len(sender.replies) != 1 {
		t.Fatalf("default Slack delivery blocked: %v %+v", err, sender.replies)
	}
	if sender.replies[0].ProgressReplyID != "" || !strings.Contains(sender.replies[0].Text, "Web 发起的结果") {
		t.Fatalf("unexpected projected reply: %+v", sender.replies[0])
	}
}
