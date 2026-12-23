package lark

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

type replyDeliveryStoreStub struct {
	saved   []json.RawMessage
	replies []imgateway.Reply
}

func (store *replyDeliveryStoreStub) SaveReplyDelivery(_ context.Context, reply imgateway.Reply, delivery json.RawMessage) error {
	store.saved = append(store.saved, append(json.RawMessage(nil), delivery...))
	store.replies = append(store.replies, reply)
	return nil
}

func (store *replyDeliveryStoreStub) latest(t *testing.T) replyDelivery {
	t.Helper()
	if len(store.saved) == 0 {
		t.Fatal("no reply delivery was saved")
	}
	var delivery replyDelivery
	if err := json.Unmarshal(store.saved[len(store.saved)-1], &delivery); err != nil {
		t.Fatal(err)
	}
	return delivery
}

type platformCardKitStub struct {
	creates, sends, contents, closes, updates []string
	contentErr                                error
	updateStreamingErr                        error
	reopens                                   []string
}

func (stub *platformCardKitStub) Create(_ context.Context, card string) (string, error) {
	stub.creates = append(stub.creates, card)
	return "card-1", nil
}
func (stub *platformCardKitStub) Send(_ context.Context, _ imgateway.Reply, cardID, uuid string) (string, error) {
	stub.sends = append(stub.sends, cardID+"|"+uuid)
	return "message-1", nil
}
func (stub *platformCardKitStub) Content(_ context.Context, cardID, text, uuid string, sequence int) error {
	stub.contents = append(stub.contents, cardID+"|"+text+"|"+uuid+"|"+fmt.Sprint(sequence))
	return stub.contentErr
}
func (stub *platformCardKitStub) Close(_ context.Context, cardID, uuid string, sequence int) error {
	stub.closes = append(stub.closes, cardID+"|"+uuid+"|"+fmt.Sprint(sequence))
	return nil
}
func (stub *platformCardKitStub) Reopen(_ context.Context, cardID, uuid string, sequence int) error {
	stub.reopens = append(stub.reopens, cardID+"|"+uuid+"|"+fmt.Sprint(sequence))
	return nil
}
func (stub *platformCardKitStub) Update(_ context.Context, cardID, card, uuid string, sequence int) error {
	stub.updates = append(stub.updates, cardID+"|"+card+"|"+uuid+"|"+fmt.Sprint(sequence))
	if stub.updateStreamingErr != nil && strings.Contains(card, `"streaming_mode":true`) {
		return stub.updateStreamingErr
	}
	return nil
}

type closedStreamingError struct{}

func (closedStreamingError) Error() string             { return "streaming closed" }
func (closedStreamingError) CardStreamingClosed() bool { return true }

type hookTransport struct {
	handler func(context.Context, *channeltypes.NormalizedMessage) error
}

func (transport *hookTransport) OnMessage(handler func(context.Context, *channeltypes.NormalizedMessage) error) {
	transport.handler = handler
}
func (*hookTransport) Send(context.Context, *channeltypes.SendInput) (*channeltypes.SendResult, error) {
	return &channeltypes.SendResult{}, nil
}
func (*hookTransport) Start(context.Context) error { return nil }
func (*hookTransport) Stop(context.Context) error  { return nil }

func TestSDKAdapterInboundHookConsumesUnsupportedContentBeforeApplication(t *testing.T) {
	transport := &hookTransport{}
	called := false
	adapter, err := newSDKAdapter(SDKConfig{Provider: "lark", TenantID: "tenant", InboundHook: func(_ context.Context, event imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
		called = event.UnsupportedContent && event.Text == ""
		return event, true, nil
	}, HandleInbound: func(context.Context, imgateway.InboundEvent) error { return nil }, AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil }}, transport)
	if err != nil || adapter == nil || transport.handler == nil {
		t.Fatalf("adapter=%#v err=%v", adapter, err)
	}
	err = transport.handler(t.Context(), &channeltypes.NormalizedMessage{EventID: "event", MessageID: "message", ChatID: "chat", ChatType: "p2p", UserID: "user", RawContentType: "file", Content: `{"file_key":"secret"}`})
	if err != nil || !called {
		t.Fatalf("hook called=%v err=%v", called, err)
	}
}
func TestSDKAdapterSendBotReplyCreatesStaticCardEntity(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	err := adapter.SendBotReply(t.Context(), imgateway.Reply{ID: "reply-1", ChatID: "chat-1", Text: "done"})
	if err != nil || len(cards.creates) != 1 || len(cards.sends) != 1 || len(cards.contents) != 0 || len(store.saved) != 4 {
		t.Fatalf("creates=%#v sends=%#v contents=%#v saved=%#v err=%v", cards.creates, cards.sends, cards.contents, store.saved, err)
	}
	if delivery := store.latest(t); !strings.Contains(cards.creates[0], `"streaming_mode":false`) || !strings.Contains(cards.creates[0], platformCardContentElementID) || !delivery.Closed || delivery.CardID != "card-1" || delivery.MessageID != "message-1" || store.replies[len(store.replies)-1].ExternalMessageID != "message-1" {
		t.Fatalf("card=%s delivery=%#v", cards.creates[0], delivery)
	}
}

func TestSDKAdapterSendBotReplyStreamsThenClosesInOrder(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	stream := imgateway.Reply{ID: "reply-2", ChatID: "chat-1", Streaming: true, Revision: 1, Text: "first"}
	if err := adapter.SendBotReply(t.Context(), stream); err != nil || len(cards.contents) != 1 || !strings.HasSuffix(cards.contents[0], "|1") || len(cards.closes) != 0 {
		t.Fatalf("contents=%#v closes=%#v err=%v", cards.contents, cards.closes, err)
	}
	if strings.Contains(cards.creates[0], `"content":"first"`) {
		t.Fatalf("initial stream card must be empty so the first content update types: %s", cards.creates[0])
	}
	terminal := stream
	terminal.Streaming, terminal.Revision, terminal.Text = false, 2, "final"
	terminal.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), terminal); err != nil || len(cards.contents) != 2 || !strings.HasSuffix(cards.contents[1], "|2") || len(cards.updates) != 1 || !strings.HasSuffix(cards.updates[0], "|3") || !store.latest(t).Closed {
		t.Fatalf("contents=%#v updates=%#v delivery=%#v err=%v", cards.contents, cards.updates, store.latest(t), err)
	}
}

func TestSDKAdapterSendBotReplyUsesCardUpdateWhenTerminalStreamExpired(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{contentErr: closedStreamingError{}}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	delivery, _ := json.Marshal(replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 1})
	reply := imgateway.Reply{ID: "reply-3", ChatID: "chat-1", Revision: 2, Text: "final", Delivery: delivery}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.contents) != 1 || len(cards.updates) != 1 || !strings.HasSuffix(cards.contents[0], "|2") || !strings.HasSuffix(cards.updates[0], "|2") || !store.latest(t).Closed {
		t.Fatalf("contents=%#v updates=%#v delivery=%#v err=%v", cards.contents, cards.updates, store.latest(t), err)
	}
}

func TestSDKAdapterSendBotReplyResumesPersistedContentOperation(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	pending := cardOperation{Kind: "content", UUID: "persisted-uuid", Sequence: 4, Text: "already persisted"}
	delivery, _ := json.Marshal(replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 3, Pending: &pending})
	reply := imgateway.Reply{ID: "reply-4", ChatID: "chat-1", Streaming: true, Text: "newer text", Delivery: delivery}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.contents) != 2 || cards.contents[0] != "card-1|already persisted|persisted-uuid|4" || !strings.HasPrefix(cards.contents[1], "card-1|newer text|") || !strings.HasSuffix(cards.contents[1], "|5") || store.latest(t).Sequence != 5 || store.latest(t).Pending != nil {
		t.Fatalf("contents=%#v delivery=%#v err=%v", cards.contents, store.latest(t), err)
	}
}

func TestSDKAdapterSendBotReplyReplaysOldContentThenWritesCurrentTerminalText(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	pending := cardOperation{Kind: "content", UUID: "old-content", Sequence: 4, Text: "old snapshot"}
	delivery, _ := json.Marshal(replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 3, Pending: &pending})
	reply := imgateway.Reply{ID: "reply-5", ChatID: "chat-1", Revision: 9, Text: "final snapshot", Delivery: delivery}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.contents) != 2 || cards.contents[0] != "card-1|old snapshot|old-content|4" || !strings.HasPrefix(cards.contents[1], "card-1|final snapshot|") || !strings.HasSuffix(cards.contents[1], "|5") || len(cards.updates) != 1 || !strings.HasSuffix(cards.updates[0], "|6") || !store.latest(t).Closed {
		t.Fatalf("contents=%#v updates=%#v delivery=%#v err=%v", cards.contents, cards.updates, store.latest(t), err)
	}
}

func TestSDKAdapterSendBotReplyRecoversStreamingCreateIntoFinalContent(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	streamCard, err := renderPlatformReplyCard("", true)
	if err != nil {
		t.Fatal(err)
	}
	pending := cardOperation{Kind: "create", UUID: "old-create", Text: streamCard}
	delivery, _ := json.Marshal(replyDelivery{Pending: &pending})
	reply := imgateway.Reply{ID: "reply-6", ChatID: "chat-1", Revision: 2, Text: "final after create", Delivery: delivery}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.creates) != 1 || len(cards.sends) != 1 || len(cards.contents) != 1 || !strings.HasSuffix(cards.contents[0], "|1") || len(cards.updates) != 1 || !strings.HasSuffix(cards.updates[0], "|2") || !store.latest(t).Closed {
		t.Fatalf("creates=%#v sends=%#v contents=%#v updates=%#v delivery=%#v err=%v", cards.creates, cards.sends, cards.contents, cards.updates, store.latest(t), err)
	}
}

func TestRenderPlatformReplyCardMarksLongResultAndKeepsUTF8(t *testing.T) {
	text := strings.Repeat("界", platformCardTextLimitBytes)
	card, err := renderPlatformReplyCard(text, false)
	var body struct {
		Body struct {
			Elements []struct {
				Content string `json:"content"`
			} `json:"elements"`
		} `json:"body"`
	}
	if err != nil || json.Unmarshal([]byte(card), &body) != nil || !utf8.ValidString(card) || len(body.Body.Elements) != 1 || !strings.Contains(body.Body.Elements[0].Content, platformCardTruncatedNotice) || len(card) > 30*1024 {
		t.Fatalf("bytes=%d valid=%v card=%q err=%v", len(card), utf8.ValidString(card), card, err)
	}
}

func TestPlatformReplyCardShowsActionsOnlyAfterFinalAnswer(t *testing.T) {
	reply := imgateway.Reply{ID: "reply-7", ChatID: "chat", Text: "**回答**", Streaming: true, AnswerActions: true}
	stream, err := renderPlatformReply(reply)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stream, "reply_regenerate") || strings.Contains(stream, "reply_followup") || strings.Contains(stream, "reply_copy_panel") {
		t.Fatalf("stream leaked actions: %s", stream)
	}
	reply.Streaming = false
	final, err := renderPlatformReply(reply)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"reply_content", "reply_regenerate", "reply_followup", "reply_copy_panel", "reply_followup_input", "collapsible_panel"} {
		if !strings.Contains(final, want) {
			t.Fatalf("final missing %q: %s", want, final)
		}
	}
	var card struct {
		Body struct {
			Elements []map[string]any `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(final), &card); err != nil {
		t.Fatal(err)
	}
	if card.Body.Elements[0]["content"] != "**回答**" || len(card.Body.Elements) != 4 {
		t.Fatalf("elements=%#v", card.Body.Elements)
	}
}

func TestPlatformReplyCardKeepsLongCopyPreviewWithinLimit(t *testing.T) {
	for _, text := range []string{strings.Repeat("带`引号\\", 5000), strings.Repeat("`", 40*1024), strings.Repeat("~", 40*1024), strings.Repeat("界\n\t\u0000", 10*1024)} {
		reply := imgateway.Reply{ID: "reply-long", Text: text, AnswerActions: true}
		raw, err := renderPlatformReply(reply)
		if err != nil || len(raw) > platformCardLimitBytes || !utf8.ValidString(raw) || !strings.Contains(raw, "完整 Markdown 文件") || !strings.Contains(raw, platformCardContentElementID) {
			t.Fatalf("input=%q bytes=%d valid=%v err=%v", text[:min(len(text), 20)], len(raw), utf8.ValidString(raw), err)
		}
	}
	if block := platformCopyCodeBlock("a```b"); !strings.HasPrefix(block, "````text\n") || !strings.HasSuffix(block, "\n````") {
		t.Fatalf("unsafe fence: %q", block)
	}
}

func TestSDKAdapterTerminalUpdateRecoversSameOperation(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	card, err := renderPlatformReply(imgateway.Reply{ID: "reply-8", Text: "final", AnswerActions: true})
	if err != nil {
		t.Fatal(err)
	}
	pending := cardOperation{Kind: "update", UUID: "persisted-update", Sequence: 7, Text: card}
	delivery, _ := json.Marshal(replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 6, Pending: &pending})
	reply := imgateway.Reply{ID: "reply-8", ChatID: "chat", Text: "final", AnswerActions: true, Delivery: delivery}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 1 || !strings.HasSuffix(cards.updates[0], "|persisted-update|7") || len(cards.contents) != 0 || !store.latest(t).Closed {
		t.Fatalf("updates=%#v contents=%#v delivery=%#v err=%v", cards.updates, cards.contents, store.latest(t), err)
	}
}

func TestSDKAdapterAnswerActionsAppearAfterStreamCompletes(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	stream := imgateway.Reply{ID: "reply-action", ChatID: "chat", Text: "部分回答", Streaming: true, AnswerActions: true}
	if err := adapter.SendBotReply(t.Context(), stream); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cards.creates[0], "reply_regenerate") {
		t.Fatalf("stream card already includes actions: %s", cards.creates[0])
	}
	final := stream
	final.Text, final.Streaming, final.Delivery = "完整回答", false, store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), final); err != nil {
		t.Fatal(err)
	}
	if len(cards.updates) != 1 || !strings.Contains(cards.updates[0], "reply_regenerate") || !strings.Contains(cards.updates[0], "reply_followup") || len(cards.closes) != 0 || !store.latest(t).Closed {
		t.Fatalf("updates=%#v closes=%#v delivery=%#v", cards.updates, cards.closes, store.latest(t))
	}
}

func TestSDKAdapterRecoversLegacyPendingSettings(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	pending := cardOperation{Kind: "settings", UUID: "legacy-settings", Sequence: 4}
	delivery, _ := json.Marshal(replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 3, Pending: &pending})
	reply := imgateway.Reply{ID: "reply-legacy", ChatID: "chat", Text: "done", Delivery: delivery}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.closes) != 1 || cards.closes[0] != "card-1|legacy-settings|4" || len(cards.updates) != 0 || !store.latest(t).Closed {
		t.Fatalf("closes=%#v updates=%#v delivery=%#v err=%v", cards.closes, cards.updates, store.latest(t), err)
	}
}

func TestSDKAdapterMutableControlCardUpdatesByDigestAfterClosed(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	view := &imgateway.SessionControlView{Revision: 1, Mode: "Agent", Target: "项目", ConversationID: "conversation"}
	reply := imgateway.Reply{ID: "control-1", ChatID: "chat", View: &imgateway.ConversationView{Control: view}}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.creates) != 1 || !store.latest(t).Closed || !store.latest(t).Mutable {
		t.Fatalf("creates=%#v delivery=%#v err=%v", cards.creates, store.latest(t), err)
	}
	view.Revision, view.Notice = 2, "模型已更新"
	reply.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 1 || !strings.HasSuffix(cards.updates[0], "|1") {
		t.Fatalf("updates=%#v err=%v", cards.updates, err)
	}
	reply.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 1 || store.latest(t).Sequence != 1 {
		t.Fatalf("updates=%#v delivery=%#v err=%v", cards.updates, store.latest(t), err)
	}
}

func TestSDKAdapterExpiredStreamContinuesWithFullUpdates(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{contentErr: closedStreamingError{}}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	reply := imgateway.Reply{ID: "answer-expired", ChatID: "chat", Text: "开始", Streaming: true, AnswerActions: true}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 1 || !store.latest(t).StreamExpired || !store.latest(t).Closed || strings.Contains(cards.updates[0], "reply_regenerate") {
		t.Fatalf("updates=%#v delivery=%#v err=%v", cards.updates, store.latest(t), err)
	}
	reply.Text, reply.Delivery = "仍在运行", store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 2 || !store.latest(t).StreamExpired || store.latest(t).Sequence != 2 {
		t.Fatalf("updates=%#v delivery=%#v err=%v", cards.updates, store.latest(t), err)
	}
	reply.Text, reply.Streaming, reply.Delivery = "完成", false, store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 3 || store.latest(t).StreamExpired || !strings.Contains(cards.updates[2], "reply_regenerate") {
		t.Fatalf("updates=%#v delivery=%#v err=%v", cards.updates, store.latest(t), err)
	}
}

func TestSDKAdapterShowsFrozenAnswerMetadataBeforeCompletion(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	reply := imgateway.Reply{ID: "answer-meta", ChatID: "chat", Text: "正在思考", Streaming: true}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	reply.Delivery = store.saved[len(store.saved)-1]
	reply.Text = "正在生成"
	reply.View = &imgateway.ConversationView{Answer: &imgateway.AnswerView{Agent: "研究员", Model: "模型 A", State: "running", TurnID: "turn-1"}}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 1 || !strings.Contains(cards.updates[0], "模型 A") || !strings.Contains(cards.updates[0], `"streaming_mode":true`) || len(cards.contents) != 2 || store.latest(t).Closed || store.latest(t).Sequence != 3 {
		t.Fatalf("updates=%#v contents=%#v delivery=%#v err=%v", cards.updates, cards.contents, store.latest(t), err)
	}
	reply.Delivery = store.saved[len(store.saved)-1]
	reply.Text = "生成中"
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 1 || len(cards.contents) != 3 {
		t.Fatalf("updates=%#v contents=%#v err=%v", cards.updates, cards.contents, err)
	}
}

func TestSDKAdapterRecognizedClosedStreamingUpdateFallsBackAtSameSequence(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{updateStreamingErr: closedStreamingError{}}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	reply := imgateway.Reply{ID: "answer-update-closed", ChatID: "chat", Text: "正在思考", Streaming: true}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	reply.Delivery = store.saved[len(store.saved)-1]
	reply.View = &imgateway.ConversationView{Answer: &imgateway.AnswerView{Agent: "研究员", Model: "模型 A", State: "running"}}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 2 || !strings.Contains(cards.updates[0], `"streaming_mode":true`) || !strings.Contains(cards.updates[1], `"streaming_mode":false`) || !strings.HasSuffix(cards.updates[0], "|2") || !strings.HasSuffix(cards.updates[1], "|2") || !store.latest(t).StreamExpired {
		t.Fatalf("updates=%#v delivery=%#v err=%v", cards.updates, store.latest(t), err)
	}
	reply.Delivery = store.saved[len(store.saved)-1]
	if err := adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.updates) != 2 {
		t.Fatalf("duplicate updates=%#v err=%v", cards.updates, err)
	}
}

func TestLarkPlatformCardKitUsesOfficialHTTPContract(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/open-apis/auth/v3/tenant_access_token/internal" && r.Header.Get("Authorization") != "Bearer tenant-token" {
			t.Errorf("authorization=%q", r.Header.Get("Authorization"))
		}
		var body map[string]any
		if r.Body != nil && r.URL.Path != "/open-apis/auth/v3/tenant_access_token/internal" {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode %s: %v", r.URL.Path, err)
			}
		}
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			calls = append(calls, "token")
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tenant-token","expire":7200}`))
		case "/open-apis/cardkit/v1/cards":
			calls = append(calls, "create")
			if r.Method != http.MethodPost || body["type"] != "card_json" {
				t.Errorf("create method=%s body=%#v", r.Method, body)
			}
			var card map[string]any
			if data, ok := body["data"].(string); !ok || json.Unmarshal([]byte(data), &card) != nil || card["schema"] != "2.0" {
				t.Errorf("create card=%#v", body["data"])
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"card_id":"card-http"}}`))
		case "/open-apis/im/v1/messages":
			calls = append(calls, "send")
			if r.Method != http.MethodPost || r.URL.Query().Get("receive_id_type") != "chat_id" || body["msg_type"] != "interactive" || body["uuid"] != "send-uuid" {
				t.Errorf("send method=%s query=%q body=%#v", r.Method, r.URL.RawQuery, body)
			}
			var content map[string]any
			if raw, ok := body["content"].(string); !ok || json.Unmarshal([]byte(raw), &content) != nil || content["type"] != "card" {
				t.Errorf("send content=%#v", body["content"])
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"message-http"}}`))
		case "/open-apis/cardkit/v1/cards/card-http/elements/reply_content/content":
			calls = append(calls, "content")
			if r.Method != http.MethodPut || body["uuid"] != "content-uuid" || body["content"] != "streamed text" || body["sequence"] != float64(1) {
				t.Errorf("content method=%s body=%#v", r.Method, body)
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		case "/open-apis/cardkit/v1/cards/card-http/settings":
			calls = append(calls, "settings")
			if r.Method != http.MethodPatch || body["uuid"] != "close-uuid" || body["sequence"] != float64(2) {
				t.Errorf("settings method=%s body=%#v", r.Method, body)
			}
			var settings map[string]any
			if raw, ok := body["settings"].(string); !ok || json.Unmarshal([]byte(raw), &settings) != nil || settings["config"].(map[string]any)["streaming_mode"] != false {
				t.Errorf("settings=%#v", body["settings"])
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := lark.NewClient("app-id", "app-secret", lark.WithOpenBaseUrl(server.URL))
	sender := larkPlatformCardKit{client: client}
	card, err := renderPlatformReplyCard("", true)
	if err != nil {
		t.Fatal(err)
	}
	cardID, err := sender.Create(t.Context(), card)
	if err != nil || cardID != "card-http" {
		t.Fatalf("create cardID=%q err=%v", cardID, err)
	}
	messageID, err := sender.Send(t.Context(), imgateway.Reply{ChatID: "chat-http"}, cardID, "send-uuid")
	if err != nil || messageID != "message-http" {
		t.Fatalf("send messageID=%q err=%v", messageID, err)
	}
	if err := sender.Content(t.Context(), cardID, "streamed text", "content-uuid", 1); err != nil {
		t.Fatal(err)
	}
	if err := sender.Close(t.Context(), cardID, "close-uuid", 2); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(calls, ","), "token,create,send,content,settings"; got != want {
		t.Fatalf("calls=%q want=%q", got, want)
	}
}

func TestSDKAdapterSendBotReplyRejectsDifferentProviderOrTenant(t *testing.T) {
	adapter := &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: "tenant-a"}, botReplies: &replyDeliveryStoreStub{}, platformCards: &platformCardKitStub{}}
	if err := adapter.SendBotReply(t.Context(), imgateway.Reply{ID: "reply", Text: "done", Provider: "feishu", TenantID: "tenant-a", ChatID: "chat"}); err == nil {
		t.Fatal("cross-provider reply was accepted")
	}
	if err := adapter.SendBotReply(t.Context(), imgateway.Reply{ID: "reply", Text: "done", Provider: "lark", TenantID: "tenant-b", ChatID: "chat"}); err == nil {
		t.Fatal("cross-tenant reply was accepted")
	}
}

func TestSDKAdapterThreadPolicyMovesLegacyOutboxToMainChat(t *testing.T) {
	adapter, transport, payload := sdkDeliveryFixture(t)
	adapter.config.ThreadPolicy = func(context.Context, string, string, string, string) (bool, error) { return false, nil }
	payload.Text = "result"
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, OutboxKindAssistantReply, payload)); err != nil || transport.sent == nil || transport.sent.ReplyMessageID != "" {
		t.Fatalf("sent=%#v err=%v", transport.sent, err)
	}
}

func TestSDKAdapterStreamBecomesEditableGroupResult(t *testing.T) {
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter := &SDKAdapter{botReplies: store, platformCards: cards}
	reply := imgateway.Reply{ID: "group-progress:execution", ChatID: "chat", Text: "正在思考…", Streaming: true, View: &imgateway.ConversationView{Answer: &imgateway.AnswerView{Agent: "FusionBot"}}}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	reply.ID, reply.Streaming, reply.View = "groupchat:result", false, nil
	reply.Delivery = store.saved[len(store.saved)-1]
	reply.Text = "最终回答"
	reply.Interaction = &imgateway.InteractionView{Title: "FusionBot", Result: reply.Text}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	if !store.latest(t).Closed || !store.latest(t).Mutable {
		t.Fatalf("final lost editable contract: %+v", store.latest(t))
	}
	updates := len(cards.updates)
	reply.ID, reply.Revision = "groupchat:revision", 2
	reply.Delivery = store.saved[len(store.saved)-1]
	reply.Text = "修订后的最终回答"
	reply.Interaction.Result = reply.Text
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	if len(cards.creates) != 1 || len(cards.sends) != 1 || len(cards.updates) != updates+1 || !strings.Contains(cards.updates[len(cards.updates)-1], reply.Text) {
		t.Fatalf("revision did not update original card: %+v", cards)
	}
}
