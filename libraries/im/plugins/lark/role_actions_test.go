package lark

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

type roleCardActionFunc func(context.Context, imgateway.RoleCardActionEvent) error

func (fn roleCardActionFunc) HandleRoleCardAction(ctx context.Context, ev imgateway.RoleCardActionEvent) error {
	return fn(ctx, ev)
}

func TestRoleAdapterWithRoleActionsAllowsAssistantCardsAndRoutesCallbacks(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	var received []imgateway.RoleCardActionEvent
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	harness.adapter.botReplies, harness.adapter.platformCards = store, cards
	harness.adapter.config.RoleActions = roleCardActionFunc(func(_ context.Context, ev imgateway.RoleCardActionEvent) error {
		received = append(received, ev)
		return nil
	})
	harness.start(t)

	// AssistantTurnView + AnswerActions are permitted when RoleActions is configured.
	reply := roleReply("role-assistant-1")
	reply.AnswerActions = true
	reply.View = &imgateway.ConversationView{
		Assistant: &imgateway.AssistantTurnView{
			TurnID:  "turn-1",
			Version: 2,
			State:   "confirmation_required",
			Confirmation: &imgateway.AssistantConfirmationView{
				ID:          "apr-1",
				OperationID: "deploy_prod",
				Summary:     "批准执行 deploy_prod",
			},
		},
	}
	if err := harness.adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatalf("SendBotReply assistant card: %v", err)
	}
	if len(cards.creates) != 1 || !strings.Contains(cards.creates[0], "assistant_confirm") {
		t.Fatalf("expected assistant confirmation card, creates=%v", cards.creates)
	}

	// Non-assistant cards (Interaction, Control, Question, TaskDraft, AgentRun) stay forbidden.
	for name, mutate := range map[string]func(*imgateway.Reply){
		"interaction": func(r *imgateway.Reply) {
			r.Interaction = &imgateway.InteractionView{Title: "审核", State: "pending", Actions: []imgateway.InteractionButton{{Label: "批准", ActionToken: strings.Repeat("a", 64)}}}
		},
		"control": func(r *imgateway.Reply) {
			r.View = &imgateway.ConversationView{Control: &imgateway.SessionControlView{}}
		},
		"question": func(r *imgateway.Reply) {
			r.View = &imgateway.ConversationView{Question: &imgateway.UserQuestionView{}}
		},
		"taskdraft": func(r *imgateway.Reply) { r.View = &imgateway.ConversationView{TaskDraft: &imgateway.TaskDraftView{}} },
		"agentrun":  func(r *imgateway.Reply) { r.View = &imgateway.ConversationView{AgentRun: &imgateway.AgentRunView{}} },
	} {
		r := roleReply("forbidden-" + name)
		mutate(&r)
		if err := harness.adapter.SendBotReply(t.Context(), r); !errors.Is(err, imgateway.ErrForbidden) {
			t.Fatalf("%s: expected ErrForbidden, got %v", name, err)
		}
	}

	// Official callback with matching AppID and user open_id reaches RoleActions with frozen RoleIngress and SenderTenantKey.
	confirmPayload, _ := json.Marshal(map[string]any{
		"schema": "2.0",
		"header": map[string]string{"event_id": "evt-confirm-1", "app_id": roleAppID},
		"event": map[string]any{
			"operator": map[string]string{"open_id": "ou_alice", "tenant_key": "lark-org-tenant"},
			"context":  map[string]string{"open_message_id": "om_card_1", "open_chat_id": "oc_chat"},
			"action": map[string]any{
				"value": map[string]any{
					"action":  "assistant_confirm",
					"replyId": "role-assistant-1",
					"control": map[string]any{"revision": 2, "value": "apr-1"},
				},
			},
		},
	})
	var cb callback.CardActionTriggerEvent
	if err := json.Unmarshal(confirmPayload, &cb); err != nil {
		t.Fatal(err)
	}
	resp, err := harness.adapter.handleOfficialCardAction(t.Context(), &cb)
	if err != nil || resp.Toast.Type != "success" {
		t.Fatalf("confirm callback resp=%+v err=%v", resp, err)
	}
	if len(received) != 1 {
		t.Fatalf("received=%d, want 1", len(received))
	}
	ev := received[0]
	if ev.Role != testRoleIngress() || ev.SenderExternalID != "ou_alice" || ev.SenderTenantKey != "lark-org-tenant" || ev.Action.Action != "assistant_confirm" {
		t.Fatalf("routed role event=%+v", ev)
	}

	// Followup action is allowed; bot self-click, mismatched AppID, and non-whitelisted action are rejected.
	if err := harness.adapter.handleCardAction(t.Context(), &channeltypes.CardActionEvent{
		EventID: "evt-followup", ChatID: "oc_chat", MessageID: "om_card_1",
		Operator: channeltypes.CardActionOperator{OpenID: "ou_alice", TenantKey: "lark-org-tenant"},
		Action:   channeltypes.CardActionPayload{Value: map[string]any{"action": "reply_followup", "replyId": "role-assistant-1"}, InputValue: "继续追问"},
	}); err != nil || len(received) != 2 || received[1].Action.Answer != "继续追问" {
		t.Fatalf("followup err=%v received=%+v", err, received)
	}

	if err := harness.adapter.handleCardAction(t.Context(), &channeltypes.CardActionEvent{
		EventID: "evt-self", ChatID: "oc_chat", MessageID: "om_card_1",
		Operator: channeltypes.CardActionOperator{OpenID: roleBotOpen},
		Action:   channeltypes.CardActionPayload{Value: map[string]any{"action": "reply_regenerate", "replyId": "role-assistant-1"}},
	}); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("self click err=%v, want ErrForbidden", err)
	}

	if err := harness.adapter.handleCardAction(t.Context(), &channeltypes.CardActionEvent{
		EventID: "evt-control", ChatID: "oc_chat", MessageID: "om_card_1",
		Operator: channeltypes.CardActionOperator{OpenID: "ou_alice"},
		Action:   channeltypes.CardActionPayload{Value: map[string]any{"action": "control_refresh", "replyId": "role-assistant-1", "control": map[string]any{"revision": 1}}},
	}); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("disallowed action err=%v, want ErrForbidden", err)
	}

	wrongAppPayload, _ := json.Marshal(map[string]any{
		"schema": "2.0",
		"header": map[string]string{"event_id": "evt-wrong-app", "app_id": "cli_other_app"},
		"event": map[string]any{
			"operator": map[string]string{"open_id": "ou_alice"},
			"context":  map[string]string{"open_message_id": "om_card_1", "open_chat_id": "oc_chat"},
			"action":   map[string]any{"value": map[string]any{"action": "reply_regenerate", "replyId": "role-assistant-1"}},
		},
	})
	var wrongApp callback.CardActionTriggerEvent
	_ = json.Unmarshal(wrongAppPayload, &wrongApp)
	wrongResp, err := harness.adapter.handleOfficialCardAction(t.Context(), &wrongApp)
	if err != nil || wrongResp.Toast.Type != "error" || len(received) != 2 {
		t.Fatalf("wrong app resp=%+v err=%v len=%d", wrongResp, err, len(received))
	}
}

func TestPlatformAdapterRejectsRoleActionsConfig(t *testing.T) {
	_, err := newSDKAdapter(SDKConfig{
		Provider:          "lark",
		TenantID:          "tenant-a",
		HandleInbound:     func(context.Context, imgateway.InboundEvent) error { return nil },
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
		RoleActions:       roleCardActionFunc(func(context.Context, imgateway.RoleCardActionEvent) error { return nil }),
	}, &transportStub{})
	if !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatalf("expected ErrInvalid when platform adapter sets RoleActions, got %v", err)
	}
}

func TestCardKitPermissionDeniedFallsBackToStaticInteractiveCardAndPatchesInPlace(t *testing.T) {
	var creates, patches, files int
	var lastPatchedCard string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tok","expire":7200}`))
		case "/open-apis/cardkit/v1/cards":
			// Simulate missing cardkit:card:write scope.
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":99991672,"msg":"Access denied. One of the following scopes is required: [cardkit:card:write]"}`))
		case "/open-apis/im/v1/messages":
			creates++
			_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_static_1"}}`))
		case "/open-apis/im/v1/messages/om_static_1":
			patches++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastPatchedCard, _ = body["content"].(string)
			_, _ = w.Write([]byte(`{"code":0}`))
		case "/open-apis/im/v1/files":
			files++
			_, _ = w.Write([]byte(`{"code":0,"data":{"file_key":"file_static_1"}}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := lark.NewClient("app", "sec", lark.WithOpenBaseUrl(server.URL))
	store := &replyDeliveryStoreStub{}
	adapter := &SDKAdapter{
		botReplies:    store,
		platformCards: larkPlatformCardKit{client: client},
		creator:       larkCardCreator{client: client},
		mainCards:     larkChatCardCreator{client: client},
		patcher:       larkCardPatcher{client: client},
		longAnswers:   larkLongAnswerSender{client: client},
	}

	// 1. Running state falls back to static interactive card on 99991672.
	r1 := assistantReply(1, "running", "正在查询知识库…")
	if err := adapter.SendBotReply(t.Context(), r1); err != nil {
		t.Fatalf("r1 SendBotReply: %v", err)
	}
	if creates != 1 || patches != 0 {
		t.Fatalf("r1 creates=%d patches=%d", creates, patches)
	}
	if d := store.latest(t); !d.StaticCard || d.MessageID != "om_static_1" || !d.Closed {
		t.Fatalf("r1 delivery=%+v", d)
	}

	// 2. Confirmation state patches the same static card in place.
	r2 := assistantReply(2, "confirmation_required", "需要确认")
	r2.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), r2); err != nil {
		t.Fatalf("r2 SendBotReply: %v", err)
	}
	if creates != 1 || patches != 1 || !strings.Contains(lastPatchedCard, "assistant_confirm") {
		t.Fatalf("r2 creates=%d patches=%d card=%s", creates, patches, lastPatchedCard)
	}

	// 3. Completed long answer patches in place and sends full .md attachment.
	r3 := assistantReply(3, "completed", strings.Repeat("长正文结果", 5000))
	r3.AnswerActions = true
	r3.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), r3); err != nil {
		t.Fatalf("r3 SendBotReply: %v", err)
	}
	if creates != 2 || patches != 2 || files != 1 {
		t.Fatalf("r3 creates=%d patches=%d files=%d", creates, patches, files)
	}
}
