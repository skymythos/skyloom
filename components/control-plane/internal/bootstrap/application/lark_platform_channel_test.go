package application

import (
	"context"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type platformChannelStore struct {
	botchannel.Store
	enqueued     []botchannel.Event
	resolveCalls int
	lookup       botchannel.Route
	lookupErr    error
}

func (store *platformChannelStore) Enqueue(_ context.Context, event botchannel.Event) error {
	store.enqueued = append(store.enqueued, event)
	return nil
}

func (store *platformChannelStore) LoadPolicy(context.Context, string, string) (botchannel.Policy, error) {
	return botchannel.Policy{}, nil
}

func (store *platformChannelStore) ResolveRoute(_ context.Context, _ botchannel.Event, _ botchannel.Policy) (botchannel.Route, error) {
	store.resolveCalls++
	return botchannel.Route{RootID: "unexpected", ScopeID: "unexpected", Threaded: true}, nil
}

func (store *platformChannelStore) LookupRoute(context.Context, string, string, string, string) (botchannel.Route, error) {
	return store.lookup, store.lookupErr
}

func platformInbound(chatType conversation.ChatType, text string) conversation.InboundEvent {
	return conversation.InboundEvent{Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", EventID: "event", ExternalMessageID: "message", ExternalThreadID: "message", SenderExternalID: "sender", ChatType: chatType, Text: text}
}

func TestLarkPlatformHookIgnoresUnmentionedGroupMessage(t *testing.T) {
	t.Parallel()
	store := &platformChannelStore{}
	hook := (&larkPlatformChannel{store: store}).hook()
	in := platformInbound(conversation.ChatTypeGroup, "ordinary group text")
	out, handled, err := hook(t.Context(), in)
	if err != nil || !handled || store.resolveCalls != 0 || len(store.enqueued) != 0 || out.ExternalThreadID != in.ExternalThreadID {
		t.Fatalf("out=%#v handled=%v resolves=%d enqueued=%#v err=%v", out, handled, store.resolveCalls, store.enqueued, err)
	}
}

func TestLarkPlatformHookDirectEnqueuesWithoutLegacyBinding(t *testing.T) {
	t.Parallel()
	store := &platformChannelStore{}
	hook := (&larkPlatformChannel{store: store}).hook()
	_, handled, err := hook(t.Context(), platformInbound(conversation.ChatTypeDirect, "hello"))
	if err != nil || !handled || len(store.enqueued) != 1 || store.enqueued[0].ThreadID != "" {
		t.Fatalf("handled=%v enqueued=%#v err=%v", handled, store.enqueued, err)
	}
}

func TestLarkPlatformHookNewGroupQueuesBySpeakerWithoutLegacyBinding(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"你是谁", "你分配一个开发任务给developer", "/workspace workspace-a"} {
		t.Run(text, func(t *testing.T) {
			store := &platformChannelStore{}
			hook := (&larkPlatformChannel{store: store}).hook()
			in := platformInbound(conversation.ChatTypeGroup, text)
			in.MentionedBot = true
			_, handled, err := hook(t.Context(), in)
			if err != nil || !handled || len(store.enqueued) != 1 || store.enqueued[0].SenderID != in.SenderExternalID || !store.enqueued[0].Group {
				t.Fatalf("handled=%v enqueued=%#v err=%v", handled, store.enqueued, err)
			}
		})
	}
}

func TestLarkPlatformThreadPolicyDefaultsOffAndPreservesFrozenRoute(t *testing.T) {
	t.Parallel()
	store := &platformChannelStore{lookupErr: botchannel.ErrNotFound}
	channel := &larkPlatformChannel{store: store}
	threaded, err := channel.threaded(t.Context(), "lark", "tenant", "chat", "legacy-root")
	if err != nil || threaded {
		t.Fatalf("unknown root threaded=%v err=%v", threaded, err)
	}
	store.lookupErr = nil
	store.lookup = botchannel.Route{RootID: "frozen-root", Threaded: false}
	threaded, err = channel.threaded(t.Context(), "lark", "tenant", "chat", "frozen-root")
	if err != nil || threaded {
		t.Fatalf("frozen false threaded=%v err=%v", threaded, err)
	}
	store.lookup.Threaded = true
	threaded, err = channel.threaded(t.Context(), "lark", "tenant", "chat", "frozen-root")
	if err != nil || !threaded {
		t.Fatalf("explicit frozen topic changed: threaded=%v err=%v", threaded, err)
	}
}

func TestLarkPlatformHookOrdinaryGroupQuoteReplyAndMessageRecallLifecycle(t *testing.T) {
	t.Parallel()
	store := &platformChannelStore{lookup: botchannel.Route{RootID: "om_bot_root_1", ScopeID: "scope-1"}}
	channel := &larkPlatformChannel{store: store}
	in := platformInbound(conversation.ChatTypeGroup, "普通群引用续问")
	in.ExternalThreadID = ""
	in.RootMessageID = "om_bot_root_1"
	in.ParentMessageID = "om_bot_reply_1"
	_, handled, err := channel.hook()(t.Context(), in)
	if err != nil || !handled || len(store.enqueued) != 1 || store.enqueued[0].ThreadID != "om_bot_root_1" {
		t.Fatalf("ordinary quote reply not routed: handled=%v enqueued=%#v err=%v", handled, store.enqueued, err)
	}

	var recalledMsgID string
	bootstrap := larkChannelBootstrap{Provider: "lark", OrganizationID: "org", TenantID: "tenant", AppID: "app"}
	channel.onMessageRecalled = func(_ context.Context, _ larkChannelBootstrap, ev imgateway.MessageLifecycleEvent) error {
		recalledMsgID = ev.ExternalMessageID
		return nil
	}
	cb := channel.messageLifecycle(bootstrap)
	if err := cb(t.Context(), imgateway.MessageLifecycleEvent{
		Provider: "lark", TenantID: "tenant", AppID: "app",
		ExternalChatID: "chat", ExternalMessageID: "om_recalled_1", Kind: imgateway.MessageLifecycleRecalled,
	}); err != nil || recalledMsgID != "om_recalled_1" {
		t.Fatalf("messageLifecycle recall failed: id=%q err=%v", recalledMsgID, err)
	}
}

func TestLarkPlatformHookHonorsMultiMentionYield(t *testing.T) {
	t.Parallel()
	bootstrap := larkChannelBootstrap{Provider: "lark", OrganizationID: "org", TenantID: "tenant", AppID: "app"}
	store := &platformChannelStore{}
	ch := &larkPlatformChannel{
		store: store,
		onGroupMentionClaim: func(context.Context, larkChannelBootstrap, conversation.InboundEvent) bool {
			return true
		},
	}
	in := platformInbound(conversation.ChatTypeGroup, "hello both")
	in.MentionedBot = true
	if _, handled, err := ch.hook(bootstrap)(t.Context(), in); err != nil || !handled || len(store.enqueued) != 0 {
		t.Fatalf("expected yield without enqueue: handled=%v enqueued=%d err=%v", handled, len(store.enqueued), err)
	}

	ch.onGroupMentionClaim = func(context.Context, larkChannelBootstrap, conversation.InboundEvent) bool {
		return false
	}
	if _, handled, err := ch.hook(bootstrap)(t.Context(), in); err != nil || !handled || len(store.enqueued) != 1 {
		t.Fatalf("expected enqueue when not yielding: handled=%v enqueued=%d err=%v", handled, len(store.enqueued), err)
	}
}
