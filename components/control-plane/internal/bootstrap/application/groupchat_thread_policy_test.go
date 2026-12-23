package application

import (
	"context"
	"testing"
	"time"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
)

type groupThreadPolicyFixture bool

func (p groupThreadPolicyFixture) LoadPolicy(context.Context, string, string) (botchannel.Policy, error) {
	return botchannel.Policy{Threaded: bool(p)}, nil
}

func TestGroupThreadCommandBypassesModelAndSharedHistory(t *testing.T) {
	t.Parallel()
	b, g, p, c := groupIMFixture(t)
	store := &platformChannelStore{}
	in := conversation.InboundEvent{Provider: c.Provider, TenantID: c.TenantID, ExternalChatID: "im-group", ExternalMessageID: "om_command", ExternalThreadID: "om_command", EventID: "command", SenderExternalID: "trusted-sender", ChatType: conversation.ChatTypeGroup, MentionedBot: true, Text: "/topic status"}
	_, handled, err := (&larkPlatformChannel{store: store, groupChats: b}).hook(c)(t.Context(), in)
	if err != nil || !handled || len(store.enqueued) != 1 {
		t.Fatalf("thread command swallowed: handled=%v queued=%v err=%v", handled, store.enqueued, err)
	}
	snapshot, err := b.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if err != nil || snapshot.CutoffSeq != 0 {
		t.Fatalf("configuration instruction leaked into model history: %+v %v", snapshot, err)
	}
}

func TestSharedGroupFreezesExplicitTopicAndDefaultsToMainChat(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name              string
		requested, policy bool
	}{{"ordinary", false, false}, {"explicit-command", true, false}, {"explicit-global-policy", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGroupExecutionFixture(t)
			c := larkChannelBootstrap{Provider: "lark", TenantID: "tenant", AppID: "app", OrganizationID: "org"}
			if err := f.service.BindChannel(t.Context(), f.p, f.g.ID, groups.Channel{Provider: c.Provider, InstallationID: groupChatInstallation(c), ExternalGroupID: "im-group"}); err != nil {
				t.Fatal(err)
			}
			b := newGroupChatIM(f.service, groupIMIdentityFixture{f.p}, groupIMAllowlist(true))
			b.threadPolicies = groupThreadPolicyFixture(tc.policy)
			if err := b.SetExecution(&groupIMRootFixture{}, f.x); err != nil {
				t.Fatal(err)
			}
			event := conversation.InboundEvent{Provider: c.Provider, TenantID: c.TenantID, ExternalChatID: "im-group", ExternalMessageID: "om_task", ExternalThreadID: "om_task", ReplyInThread: tc.requested, EventID: "event", SenderExternalID: "trusted-sender", ChatType: conversation.ChatTypeGroup, MentionedBot: true, Text: "处理任务"}
			if err := b.observe(t.Context(), c, event); err != nil {
				t.Fatal(err)
			}
			// 配置切换发生在入队后，不能移动此消息及后续输出。
			b.threadPolicies = groupThreadPolicyFixture(!tc.policy)
			// 后续版本增加入站审计字段时，重投仍保留原调用来源，不改写已接收引用。
			c.Issuer = "new-audit-issuer"
			if err := b.observe(t.Context(), c, event); err != nil {
				t.Fatalf("policy toggle broke provider replay: %v", err)
			}
			job, claimed, err := b.groups.ClaimInvocation(t.Context(), c.Provider, groupChatInstallation(c), time.Minute)
			threaded := tc.requested || tc.policy
			if err != nil || !claimed || job.Source.ReplyInThread != threaded || job.TopicID != f.g.TopicID {
				t.Fatalf("frozen reply position inconsistent: %+v claimed=%v err=%v", job, claimed, err)
			}
		})
	}
}

func TestGroupProgressAndFinalKeepRequestedChatPosition(t *testing.T) {
	t.Parallel()
	for _, requested := range []bool{false, true} {
		f, b, c, sender := groupProgressFixture(t, requested)
		projectGroupCard(t, f)
		if err := b.deliverProgress(t.Context(), c, sender); err != nil {
			t.Fatal(err)
		}
		if len(sender.replies) != 1 || sender.replies[0].Threaded != requested {
			t.Fatalf("early card routed incorrectly: %+v", sender.replies)
		}
		f.chats.detail.Turns[0].Status = chat.TurnSucceeded
		f.chats.detail.Messages = []chat.Message{{TurnID: "actual-turn", Role: "assistant", Text: "最终回答"}}
		projectGroupCard(t, f)
		if err := b.deliverPending(t.Context(), c, sender); err != nil {
			t.Fatal(err)
		}
		if len(sender.replies) != 2 || sender.replies[1].Threaded != requested || sender.replies[1].ReplyTo != sender.replies[0].ReplyTo || sender.creates != 1 {
			t.Fatalf("final answer moved or created a second card: %+v", sender.replies)
		}
	}
}
