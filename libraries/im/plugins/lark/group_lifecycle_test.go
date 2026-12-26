package lark

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestGroupLifecycleDisbandedUsesConfiguredIdentity(t *testing.T) {
	var got imgateway.GroupLifecycleEvent
	adapter := &SDKAdapter{config: SDKConfig{Provider: "feishu", TenantID: "tenant", AppID: "app", GroupLifecycle: func(_ context.Context, event imgateway.GroupLifecycleEvent) error { got = event; return nil }}}
	chat, operatorTenant := "oc_group", "external-operator-tenant"
	event := &larkim.P2ChatDisbandedV1{EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{AppID: "app", TenantKey: "tenant", EventID: "event"}}, Event: &larkim.P2ChatDisbandedV1Data{ChatId: &chat, OperatorTenantKey: &operatorTenant}}
	if err := adapter.handleChatDisbanded(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	want := imgateway.GroupLifecycleEvent{Provider: "feishu", TenantID: "tenant", AppID: "app", ExternalChatID: chat, EventID: "event", Kind: imgateway.GroupLifecycleDisbanded}
	if got != want {
		t.Fatalf("identity changed: %+v", got)
	}
	for _, change := range []func(){
		func() { event.EventV2Base.Header.AppID = "foreign-app" },
		func() { event.EventV2Base.Header.AppID = "app"; event.EventV2Base.Header.TenantKey = "foreign-tenant" },
	} {
		change()
		got = imgateway.GroupLifecycleEvent{}
		if err := adapter.handleChatDisbanded(t.Context(), event); !errors.Is(err, imgateway.ErrForbidden) || got.Kind != "" {
			t.Fatalf("foreign lifecycle accepted: %v %+v", err, got)
		}
	}
	if err := adapter.handleChatDisbanded(t.Context(), nil); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestGroupLifecycleCallbackFailureIsReturned(t *testing.T) {
	adapter := &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: "tenant", AppID: "app", GroupLifecycle: func(context.Context, imgateway.GroupLifecycleEvent) error { return imgateway.ErrUnavailable }}}
	chat := "group"
	event := &larkim.P2ChatDisbandedV1{EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{AppID: "app", EventID: "event"}}, Event: &larkim.P2ChatDisbandedV1Data{ChatId: &chat}}
	if err := adapter.handleChatDisbanded(t.Context(), event); !errors.Is(err, imgateway.ErrUnavailable) {
		t.Fatal(err)
	}
	adapter.config.GroupLifecycle = nil
	if err := adapter.handleChatDisbanded(t.Context(), nil); err != nil {
		t.Fatal("disabled callback changed original behavior")
	}
}

func TestRoleModeBotRemovedRecallQuoteReplyAndProposalCardOperator(t *testing.T) {
	t.Parallel()
	role := imgateway.RoleIngress{
		ConnectionID:      "conn-1",
		ManagedAgentID:    "agent-1",
		ExternalScope:     "cli_app_1",
		ExternalBotID:     "ou_bot_1",
		BindingGeneration: 1,
	}
	var gotLifecycle imgateway.GroupLifecycleEvent
	var gotRecall imgateway.MessageLifecycleEvent
	var gotCard imgateway.RoleCardActionEvent

	adapter := &SDKAdapter{
		config: SDKConfig{
			Provider:    "feishu",
			TenantID:    "cli_app_1",
			AppID:       "cli_app_1",
			RoleIngress: role,
			GroupLifecycle: func(_ context.Context, ev imgateway.GroupLifecycleEvent) error {
				gotLifecycle = ev
				return nil
			},
			MessageLifecycle: func(_ context.Context, ev imgateway.MessageLifecycleEvent) error {
				gotRecall = ev
				return nil
			},
			RoleActions: roleCardActionFunc(func(_ context.Context, ev imgateway.RoleCardActionEvent) error {
				gotCard = ev
				return nil
			}),
		},
		resolveUnionByOID: func(_ context.Context, openID string) string {
			if openID == "ou_admin_b" {
				return "on_admin_b_union"
			}
			return ""
		},
	}
	adapter.role.state = roleRunning
	adapter.role.verified = true

	chat, msgID := "oc_grp_1", "om_msg_1"
	removedEv := &larkim.P2ChatMemberBotDeletedV1{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{AppID: "cli_app_1", TenantKey: "tenant_ent_1", EventID: "ev-rem-1"}},
		Event:       &larkim.P2ChatMemberBotDeletedV1Data{ChatId: &chat},
	}
	if err := adapter.handleChatBotRemoved(t.Context(), removedEv); err != nil {
		t.Fatal(err)
	}
	if gotLifecycle.Kind != imgateway.GroupLifecycleBotRemoved || gotLifecycle.ExternalChatID != chat || gotLifecycle.ReceiverTenantKey != "tenant_ent_1" {
		t.Fatalf("unexpected bot removed lifecycle event: %+v", gotLifecycle)
	}

	recalledEv := &larkim.P2MessageRecalledV1{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{AppID: "cli_app_1", TenantKey: "tenant_ent_1", EventID: "ev-rec-1"}},
		Event:       &larkim.P2MessageRecalledV1Data{ChatId: &chat, MessageId: &msgID},
	}
	if err := adapter.handleMessageRecalled(t.Context(), recalledEv); err != nil {
		t.Fatal(err)
	}
	if gotRecall.Kind != imgateway.MessageLifecycleRecalled || gotRecall.ExternalMessageID != msgID {
		t.Fatalf("unexpected recall lifecycle event: %+v", gotRecall)
	}

	rootID, parentID := "om_sched_root", "om_sched_root"
	normEv, err := normalizeSDKMessage("feishu", "cli_app_1", &channeltypes.NormalizedMessage{
		EventID:   "ev-quote-1",
		MessageID: "om_reply_2",
		ChatID:    chat,
		ChatType:  "group",
		UserID:    "ou_user_1",
		Content:   "继续追问细节",
		RawEvent: &larkim.P2MessageReceiveV1{
			Event: &larkim.P2MessageReceiveV1Data{
				Message: &larkim.EventMessage{
					MessageId: new("om_reply_2"),
					RootId:    &rootID,
					ParentId:  &parentID,
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if normEv.ReplyInThread || normEv.RootMessageID != "om_sched_root" || normEv.ParentMessageID != "om_sched_root" {
		t.Fatalf("expected RootMessageID/ParentMessageID preserved on ordinary group quote-reply, got %+v", normEv)
	}

	cardEv := &channeltypes.CardActionEvent{
		EventID:   "ev-card-1",
		ChatID:    chat,
		MessageID: "om_prop_card_1",
		Operator:  channeltypes.CardActionOperator{OpenID: "ou_admin_b", UserID: "u_admin_b", TenantKey: "tenant_ent_1"},
		Action: channeltypes.CardActionPayload{
			Value: map[string]any{
				"action":    "group_schedule_confirm",
				"requestId": "prop-123",
			},
		},
	}
	if err := adapter.handleCardAction(t.Context(), cardEv); err != nil {
		t.Fatal(err)
	}
	if gotCard.Action.Action != "group_schedule_confirm" || gotCard.Action.RequestID != "prop-123" || gotCard.SenderUnionID != "on_admin_b_union" || gotCard.SenderOpenID != "ou_admin_b" {
		t.Fatalf("unexpected proposal card event: %+v", gotCard)
	}
}

func TestHandleChatBotAddedResolvesCachesAndValidatesHeader(t *testing.T) {
	t.Parallel()
	var got imgateway.GroupLifecycleEvent
	calls := 0
	adapter := &SDKAdapter{
		config: SDKConfig{
			Provider: "feishu",
			TenantID: "tenant_1",
			AppID:    "cli_app_1",
			GroupLifecycle: func(_ context.Context, ev imgateway.GroupLifecycleEvent) error {
				got = ev
				return nil
			},
		},
		resolveChatName: func(_ context.Context, chatID string) string {
			calls++
			if chatID == "oc_fallback" {
				return "Fetched Group"
			}
			return ""
		},
	}

	chat, name := "oc_named", "SkyBot Test"
	ev := &larkim.P2ChatMemberBotAddedV1{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{AppID: "cli_app_1", TenantKey: "tenant_1", EventID: "ev-add-1"}},
		Event:       &larkim.P2ChatMemberBotAddedV1Data{ChatId: &chat, Name: &name},
	}
	if err := adapter.handleChatBotAdded(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	if got.Kind != imgateway.GroupLifecycleBotAdded || got.ExternalChatID != chat || got.ChatName != "SkyBot Test" || calls != 0 {
		t.Fatalf("unexpected bot added event: %+v calls=%d", got, calls)
	}

	fbChat := "oc_fallback"
	fbEv := &larkim.P2ChatMemberBotAddedV1{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{AppID: "cli_app_1", TenantKey: "tenant_1", EventID: "ev-add-2"}},
		Event:       &larkim.P2ChatMemberBotAddedV1Data{ChatId: &fbChat},
	}
	if err := adapter.handleChatBotAdded(t.Context(), fbEv); err != nil {
		t.Fatal(err)
	}
	if got.ChatName != "Fetched Group" || calls != 1 {
		t.Fatalf("expected fallback resolver once, got %q calls=%d", got.ChatName, calls)
	}
	if err := adapter.handleChatBotAdded(t.Context(), fbEv); err != nil {
		t.Fatal(err)
	}
	if got.ChatName != "Fetched Group" || calls != 1 {
		t.Fatalf("expected cached group name without extra call, got %q calls=%d", got.ChatName, calls)
	}

	ev.EventV2Base.Header.AppID = "foreign_app"
	if err := adapter.handleChatBotAdded(t.Context(), ev); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for foreign app, got %v", err)
	}
	ev.EventV2Base.Header.AppID = "cli_app_1"
	ev.EventV2Base.Header.TenantKey = "foreign_tenant"
	if err := adapter.handleChatBotAdded(t.Context(), ev); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for foreign tenant, got %v", err)
	}
	if err := adapter.handleChatBotAdded(t.Context(), nil); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for nil event, got %v", err)
	}
}
