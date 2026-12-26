package lark

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

func TestRenderScheduleProposalCardAndDecodeActions(t *testing.T) {
	reply := imgateway.Reply{
		ID:     "proposal-card-prop-1",
		ChatID: "oc_group",
		Text:   "收到群定时任务变更提案\n- 操作：`create`",
		ScheduleProposal: &imgateway.ScheduleProposalCard{
			ProposalID: "prop-1",
			Title:      "群定时任务变更提案",
		},
	}
	raw, err := renderPlatformReply(reply)
	if err != nil {
		t.Fatalf("renderPlatformReply error: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal card: %v", err)
	}
	if !strings.Contains(raw, `"action":"group_schedule_confirm"`) || !strings.Contains(raw, `"action":"group_schedule_reject"`) || !strings.Contains(raw, `"requestId":"prop-1"`) {
		t.Fatalf("card missing callback actions: %s", raw)
	}
	if !strings.Contains(raw, `"template":"blue"`) || !strings.Contains(raw, `· 待确认`) || !strings.Contains(raw, `"confirm":`) {
		t.Fatalf("pending card missing polished header or reject confirm dialog: %s", raw)
	}
	for _, wantAction := range []string{"group_schedule_confirm", "group_schedule_reject"} {
		decoded, ok := decodeCardAction(channeltypes.CardActionPayload{
			Value: map[string]any{
				"action":    wantAction,
				"requestId": "prop-1",
			},
		})
		if !ok || decoded.Action != wantAction || decoded.RequestID != "prop-1" {
			t.Fatalf("decodeCardAction(%s) = (%+v, %v)", wantAction, decoded, ok)
		}
	}
	reply.ScheduleProposal.State = "invalid"
	if _, err := renderPlatformReply(reply); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for unknown state, got %v", err)
	}
}

func TestScheduleProposalCardInPlaceUpdateRemovesActions(t *testing.T) {
	cards := &platformCardKitStub{}
	store := &replyDeliveryStoreStub{}
	adapter := &SDKAdapter{
		config:        SDKConfig{Provider: "feishu", TenantID: "tenant-1"},
		platformCards: cards,
		botReplies:    store,
	}
	reply := imgateway.Reply{
		ID:               "proposal-card-prop-3",
		Provider:         "feishu",
		TenantID:         "tenant-1",
		ChatID:           "oc_group",
		ChatType:         imgateway.ChatTypeGroup,
		Revision:         1,
		Text:             "**每日巡检**",
		ScheduleProposal: &imgateway.ScheduleProposalCard{ProposalID: "prop-3", State: "pending"},
	}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatalf("initial send failed: %v", err)
	}
	reply.Revision = 2
	reply.Delivery = store.saved[len(store.saved)-1]
	reply.ScheduleProposal = &imgateway.ScheduleProposalCard{ProposalID: "prop-3", State: "rejected"}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatalf("update send failed: %v", err)
	}
	if len(cards.creates) != 1 || len(cards.sends) != 1 || len(cards.updates) != 1 {
		t.Fatalf("expected 1 create, 1 send, 1 update; got creates=%d sends=%d updates=%d", len(cards.creates), len(cards.sends), len(cards.updates))
	}
	updated := cards.updates[0]
	if !strings.Contains(updated, `"template":"red"`) || !strings.Contains(updated, `· 已拒绝`) || strings.Contains(updated, "group_schedule_confirm") || strings.Contains(updated, "group_schedule_reject") {
		t.Fatalf("updated card unexpected: %s", updated)
	}
}

func TestScheduleProposalCardRoleModeAuthorization(t *testing.T) {
	ingress := imgateway.RoleIngress{
		ConnectionID:      "conn-1",
		ManagedAgentID:    "ma-1",
		ExternalScope:     "tenant-1",
		ExternalBotID:     "bot-1",
		BindingGeneration: 1,
	}
	baseReply := imgateway.Reply{
		ID:                "proposal-card-prop-2",
		Provider:          "feishu",
		TenantID:          "tenant-1",
		ChatID:            "oc_group",
		ChatType:          imgateway.ChatTypeGroup,
		Text:              "提案内容",
		ConnectionID:      ingress.ConnectionID,
		ManagedAgentID:    ingress.ManagedAgentID,
		ExternalScope:     ingress.ExternalScope,
		ExternalBotID:     ingress.ExternalBotID,
		BindingGeneration: ingress.BindingGeneration,
		ScheduleProposal: &imgateway.ScheduleProposalCard{
			ProposalID: "prop-2",
		},
	}

	cards := &platformCardKitStub{}
	store := &replyDeliveryStoreStub{}
	noActionsAdapter := &SDKAdapter{
		config: SDKConfig{
			Provider:    "feishu",
			TenantID:    "tenant-1",
			RoleIngress: ingress,
		},
		platformCards: cards,
		botReplies:    store,
	}
	noActionsAdapter.role = roleLifecycle{state: roleRunning, verified: true}
	if err := noActionsAdapter.SendBotReply(t.Context(), baseReply); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when RoleActions is nil, got %v", err)
	}

	withActionsAdapter := &SDKAdapter{
		config: SDKConfig{
			Provider:    "feishu",
			TenantID:    "tenant-1",
			RoleIngress: ingress,
			RoleActions: roleActionStub{},
		},
		platformCards: cards,
		botReplies:    store,
	}
	withActionsAdapter.role = roleLifecycle{state: roleRunning, verified: true}
	if err := withActionsAdapter.SendBotReply(t.Context(), baseReply); err != nil {
		t.Fatalf("SendBotReply with RoleActions failed: %v", err)
	}
	if len(cards.creates) != 1 || len(cards.sends) != 1 || !strings.Contains(cards.creates[0], `"group_schedule_confirm"`) {
		t.Fatalf("unexpected cardkit calls: creates=%v sends=%v", cards.creates, cards.sends)
	}
}

type roleActionStub struct{}

func (roleActionStub) HandleRoleCardAction(context.Context, imgateway.RoleCardActionEvent) error {
	return nil
}
