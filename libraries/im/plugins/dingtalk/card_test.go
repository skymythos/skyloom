package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type dtActionSink struct {
	events []imgateway.RoleCardActionEvent
	err    error
}

func (s *dtActionSink) HandleRoleCardAction(_ context.Context, ev imgateway.RoleCardActionEvent) error {
	s.events = append(s.events, ev)
	return s.err
}

func TestDingTalkAICardCreateStreamFinalizeAndFallback(t *testing.T) {
	var paths []string
	var createPayload, streamPayload map[string]any
	failCreate := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			_, _ = w.Write([]byte(`{"accessToken":"tok"}`))
		case "/v1.0/card/instances/createAndDeliver":
			if failCreate {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&createPayload)
			_, _ = w.Write([]byte(`{"success":true}`))
		case "/v1.0/card/streaming":
			_ = json.NewDecoder(r.Body).Decode(&streamPayload)
			_, _ = w.Write([]byte(`{"success":true}`))
		case "/v1.0/robot/groupMessages/send":
			_, _ = w.Write([]byte(`{"processQueryKey":"fb-key"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := &receiptStore{}
	a, err := New(config(store))
	if err != nil {
		t.Fatal(err)
	}
	a.apiBase = srv.URL
	a.client = srv.Client()
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()

	base := imgateway.Reply{
		ID:                "reply-dt-1",
		Provider:          "dingtalk",
		TenantID:          "app",
		ChatID:            "cid-group",
		ChatType:          imgateway.ChatTypeGroup,
		Text:              "正在分析…",
		Streaming:         true,
		Revision:          1,
		ConnectionID:      "conn",
		ManagedAgentID:    "role",
		ExternalScope:     "app",
		ExternalBotID:     "robot",
		BindingGeneration: 1,
		View: &imgateway.ConversationView{
			Assistant: &imgateway.AssistantTurnView{TurnID: "t1", Version: 1, State: "running"},
		},
	}
	if err := a.SendBotReply(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	if createPayload["cardTemplateId"] != aiCardTemplateID || createPayload["callbackType"] != "STREAM" || store.reply.ExternalMessageID != "skycard_reply-dt-1" {
		t.Fatalf("createPayload=%v extMsg=%q", createPayload, store.reply.ExternalMessageID)
	}

	// Second frame streams update via PUT /v1.0/card/streaming with isFinalize=true.
	final := base
	final.Text = "分析完成"
	final.Streaming = false
	final.Revision = 2
	final.Delivery = append([]byte(nil), store.raw...)
	final.View = &imgateway.ConversationView{
		Assistant: &imgateway.AssistantTurnView{TurnID: "t1", Version: 2, State: "completed"},
	}
	if err := a.SendBotReply(t.Context(), final); err != nil {
		t.Fatal(err)
	}
	if streamPayload["isFull"] != true || streamPayload["isFinalize"] != true || !strings.Contains(streamPayload["content"].(string), "分析完成") {
		t.Fatalf("streamPayload=%v", streamPayload)
	}

	// Fallback mode: when createAndDeliver fails, streaming is silent and terminal sends sampleMarkdown.
	failCreate = true
	paths = nil
	store2 := &receiptStore{}
	a.cfg.BotReplies = store2
	fb := base
	fb.ID = "reply-dt-fb"
	fb.Delivery = nil
	if err := a.SendBotReply(t.Context(), fb); err != nil {
		t.Fatal(err)
	}
	var cp delivery
	_ = json.Unmarshal(store2.raw, &cp)
	if !cp.FallbackMarkdown || cp.ProcessKey != "" {
		t.Fatalf("expected silent fallback on streaming frame, cp=%+v", cp)
	}
	fbFinal := fb
	fbFinal.Streaming = false
	fbFinal.Text = "降级最终结果"
	fbFinal.Revision = 2
	fbFinal.Delivery = append([]byte(nil), store2.raw...)
	fbFinal.View = &imgateway.ConversationView{
		Assistant: &imgateway.AssistantTurnView{TurnID: "t2", Version: 2, State: "completed"},
	}
	if err := a.SendBotReply(t.Context(), fbFinal); err != nil {
		t.Fatal(err)
	}
	if store2.reply.DeliveryReceiptID != "fb-key" {
		t.Fatalf("expected fallback markdown receipt, got %q", store2.reply.DeliveryReceiptID)
	}
}

func TestDingTalkCardCallbackAndSubscription(t *testing.T) {
	sink := &dtActionSink{}
	cfg := config(&receiptStore{})
	cfg.RoleActions = sink
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	actionJSON, _ := json.Marshal(imgateway.CardAction{
		Action:  "assistant_confirm",
		ReplyID: "reply-dt-1",
		Control: &imgateway.ControlAction{Value: "apr-1", Revision: 2},
	})
	data, _ := json.Marshal(map[string]any{
		"outTrackId": "skycard_reply-dt-1",
		"userId":     "staff-1",
		"corpId":     "ding-corp",
		"spaceId":    "dtv1.card//IM_GROUP.cid-1",
		"cardActionData": map[string]any{
			"cardPrivateData": map[string]any{
				"params": map[string]any{"fusion_action": string(actionJSON)},
			},
		},
	})
	msg := streamMessage{Type: "CALLBACK", Data: string(data)}
	msg.Headers.Topic = cardCallbackTopic
	msg.Headers.MessageID = "cb-msg-1"
	ack, err := a.acknowledge(t.Context(), msg)
	if err != nil || ack.Code != 200 || len(sink.events) != 1 {
		t.Fatalf("ack=%+v err=%v events=%+v", ack, err, sink.events)
	}
	ev := sink.events[0]
	if ev.ExternalChatID != "cid-1" || ev.ExternalMessageID != "skycard_reply-dt-1" || ev.SenderExternalID != "staff-1" || ev.SenderTenantKey != "ding-corp" || ev.Action.Action != "assistant_confirm" {
		t.Fatalf("unexpected callback event: %+v", ev)
	}

	// Open request subscribes to card callback topic when RoleActions is configured.
	var openReq struct {
		Subscriptions []map[string]string `json:"subscriptions"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&openReq)
		_, _ = w.Write([]byte(`{"endpoint":"wss://wss-open-connection.dingtalk.com/ws","ticket":"t1"}`))
	}))
	defer srv.Close()
	a.apiBase = srv.URL
	a.client = srv.Client()
	if _, err := a.open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(openReq.Subscriptions) != 2 || openReq.Subscriptions[1]["topic"] != cardCallbackTopic {
		t.Fatalf("subscriptions=%+v", openReq.Subscriptions)
	}
}

func TestDingTalkScheduleProposalCardCreateAndUpdate(t *testing.T) {
	var createPayload, streamPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			_, _ = w.Write([]byte(`{"accessToken":"tok"}`))
		case "/v1.0/card/instances/createAndDeliver":
			_ = json.NewDecoder(r.Body).Decode(&createPayload)
			_, _ = w.Write([]byte(`{"success":true}`))
		case "/v1.0/card/streaming":
			_ = json.NewDecoder(r.Body).Decode(&streamPayload)
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := &receiptStore{}
	cfg := config(store)
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.apiBase, a.client = srv.URL, srv.Client()
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()

	r1 := imgateway.Reply{
		ID:                "proposal-card-p1",
		Provider:          "dingtalk",
		TenantID:          "app",
		ChatID:            "cid-group",
		ChatType:          imgateway.ChatTypeGroup,
		Text:              "**每日巡检**",
		Revision:          1,
		ConnectionID:      "conn",
		ManagedAgentID:    "role",
		ExternalScope:     "app",
		ExternalBotID:     "robot",
		BindingGeneration: 1,
		ScheduleProposal:  &imgateway.ScheduleProposalCard{ProposalID: "p1", Title: "群定时任务变更提案", State: "pending"},
	}
	if err := a.SendBotReply(t.Context(), r1); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("expected ErrForbidden without RoleActions, got %v", err)
	}
	a.cfg.RoleActions = &dtActionSink{}
	if err := a.SendBotReply(t.Context(), r1); err != nil {
		t.Fatalf("create proposal failed: %v", err)
	}
	if createPayload["outTrackId"] != "skyprop_proposal-card-p1" || store.reply.ExternalMessageID != "skyprop_proposal-card-p1" {
		t.Fatalf("createPayload=%v ext=%q", createPayload, store.reply.ExternalMessageID)
	}
	r2 := r1
	r2.Revision = 2
	r2.Delivery = append([]byte(nil), store.raw...)
	r2.ScheduleProposal = &imgateway.ScheduleProposalCard{ProposalID: "p1", Title: "群定时任务变更提案", State: "rejected"}
	if err := a.SendBotReply(t.Context(), r2); err != nil {
		t.Fatalf("update proposal failed: %v", err)
	}
	if streamPayload["isFinalize"] != true || !strings.Contains(streamPayload["content"].(string), "已拒绝") {
		t.Fatalf("streamPayload=%v", streamPayload)
	}
}
