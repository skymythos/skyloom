package lark

import (
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	"strings"
	"testing"
)

func TestInteractionCardOwnRouteAndForm(t *testing.T) {
	token := strings.Repeat("a", 64)
	card, err := renderPlatformReply(imgateway.Reply{ID: "message", Text: "已核对产物", Interaction: &imgateway.InteractionView{Title: "交付审核", State: "pending", Actions: []imgateway.InteractionButton{{Label: "要求修改", ActionToken: token, RequiresReason: true}}}})
	if err != nil || !strings.Contains(card, `"actionToken"`) || strings.Contains(card, `"turnId"`) || !strings.Contains(card, `"required":true`) {
		t.Fatal(card, err)
	}
	action, ok := decodeCardAction(channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "interaction", "actionToken": token}, FormValue: map[string]interface{}{"interaction_reason_1": "补充测试"}})
	if !ok || action.Inputs["reason"] != "补充测试" || action.TurnID != "" {
		t.Fatalf("decode %+v %v", action, ok)
	}
	if _, ok = decodeCardAction(channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "interaction", "actionToken": token, "turnId": "injected"}}); ok {
		t.Fatal("mixed legacy route accepted")
	}
	if _, ok = decodeCardAction(channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "interaction", "actionToken": token}, FormValue: map[string]interface{}{"reason": true}}); ok {
		t.Fatal("non string input accepted")
	}
}

func TestInteractionResultUpdatesOriginalCardWithoutDuplicateMessage(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{platformCards: cards, botReplies: store}
	reply := imgateway.Reply{ID: "interaction-message", Provider: "lark", TenantID: "tenant", ChatID: "chat", Revision: 1, Interaction: &imgateway.InteractionView{Title: "交付审核", State: "pending", Result: "请核对交付", Actions: []imgateway.InteractionButton{{Label: "批准", ActionToken: strings.Repeat("a", 64)}}}}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	reply.Delivery = store.saved[len(store.saved)-1]
	reply.Revision = 2
	reply.Interaction = &imgateway.InteractionView{Title: "交付审核", State: "resolved", Result: "审核已通过，等待继续。"}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	if len(cards.creates) != 1 || len(cards.sends) != 1 || len(cards.updates) != 1 || store.latest(t).MessageID != "message-1" {
		t.Fatalf("result duplicated message creates=%d sends=%d updates=%d", len(cards.creates), len(cards.sends), len(cards.updates))
	}
	if strings.Contains(cards.updates[0], "actionToken") || !strings.Contains(cards.updates[0], "审核已通过") {
		t.Fatal("resolved card kept old actions", cards.updates)
	}
	reply.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	if len(cards.updates) != 1 {
		t.Fatal("same revision rerendered")
	}
}
