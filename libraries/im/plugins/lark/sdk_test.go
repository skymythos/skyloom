package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

type outboxPayload = imgateway.OutboxPayload
type Outbox = imgateway.Outbox
type ProgressCard = imgateway.ProgressCard
type ChecklistItem = imgateway.ChecklistItem
type ProgressKey = imgateway.ProgressKey

const (
	OutboxKindTurnAccepted   = imgateway.OutboxKindTurnAccepted
	OutboxKindAssistantReply = imgateway.OutboxKindAssistantReply
	OutboxKindTurnFailed     = imgateway.OutboxKindTurnFailed
	OutboxKindTurnRejected   = imgateway.OutboxKindTurnRejected
	OutboxKindProgress       = imgateway.OutboxKindProgress
	OutboxKindFlowCompleted  = imgateway.OutboxKindFlowCompleted
	ChecklistInProgress      = imgateway.ChecklistInProgress
	ChecklistCompleted       = imgateway.ChecklistCompleted
	ChatTypeDirect           = imgateway.ChatTypeDirect
	ChatTypeGroup            = imgateway.ChatTypeGroup
)

var ErrInvalid = imgateway.ErrInvalid

func stringPointer(value string) *string { return &value }

func TestNormalizeSDKMessageUsesRootMessageInsteadOfTopicID(t *testing.T) {
	for _, test := range []struct {
		name, thread, root, want string
	}{
		{name: "root", thread: "thread-1", root: "root-1", want: "root-1"},
		{name: "topic-root", thread: "omt_topic", want: "message-1"},
		{name: "first-message", want: "message-1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw := &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{Message: &larkim.EventMessage{}}}
			if test.thread != "" {
				raw.Event.Message.ThreadId = stringPointer(test.thread)
			}
			if test.root != "" {
				raw.Event.Message.RootId = stringPointer(test.root)
			}
			event, err := normalizeSDKMessage("feishu", "tenant-1", &channeltypes.NormalizedMessage{EventID: "event-1", MessageID: "message-1", ChatID: "chat-1", ChatType: "p2p", UserID: "ou-1", Content: "需求", RawEvent: raw})
			if err != nil || event.ExternalThreadID != test.want || event.ChatType != ChatTypeDirect {
				t.Fatalf("event=%#v err=%v", event, err)
			}
		})
	}
}

type transportStub struct{ sent *channeltypes.SendInput }

func (*transportStub) OnMessage(func(context.Context, *channeltypes.NormalizedMessage) error) {}
func (*transportStub) Start(context.Context) error                                            { return nil }
func (*transportStub) Stop(context.Context) error                                             { return nil }
func (stub *transportStub) Send(_ context.Context, input *channeltypes.SendInput) (*channeltypes.SendResult, error) {
	stub.sent = input
	return &channeltypes.SendResult{MessageID: "reply-1"}, nil
}

func sdkDeliveryFixture(t *testing.T) (*SDKAdapter, *transportStub, outboxPayload) {
	t.Helper()
	transport := &transportStub{}
	return &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: "tenant-a", AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil }, ThreadPolicy: func(context.Context, string, string, string, string) (bool, error) { return true, nil }}, transport: transport}, transport, outboxPayload{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ExternalThreadID: "root-1", ExternalMessageID: "message-7", ConversationID: "conversation-1", TurnID: "turn-1"}
}
func sdkOutbox(t *testing.T, kind string, payload outboxPayload) Outbox {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return Outbox{Kind: kind, Payload: raw}
}

func TestSDKAdapterRepliesInsideOriginalThread(t *testing.T) {
	adapter, transport, payload := sdkDeliveryFixture(t)
	payload.Text = "结果"
	err := adapter.SendOutbox(t.Context(), sdkOutbox(t, "assistant.reply", payload))
	if err != nil || transport.sent == nil || transport.sent.ChatID != "group-1" || transport.sent.ReplyMessageID != "message-7" || transport.sent.Markdown != "结果" {
		t.Fatalf("sent=%#v err=%v", transport.sent, err)
	}
}

func TestSDKAdapterRefusesCrossTenantOutboxBeforeSending(t *testing.T) {
	transport := &transportStub{}
	adapter := &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: "tenant-b", AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil }}, transport: transport}
	err := adapter.SendOutbox(t.Context(), Outbox{Kind: OutboxKindTurnRejected, Payload: []byte(`{"provider":"lark","tenantId":"tenant-a","externalChatId":"chat-1","externalThreadId":"thread-1","text":"拒绝"}`)})
	if !errors.Is(err, ErrInvalid) || transport.sent != nil {
		t.Fatalf("err=%v sent=%#v", err, transport.sent)
	}
}

func TestNormalizeSDKMessageCarriesMentionsAndStripsBotPlaceholder(t *testing.T) {
	message := &channeltypes.NormalizedMessage{EventID: "event-1", MessageID: "message-1", ChatID: "group-1", ChatType: "group", UserID: "ou-alice", Content: "@_user_1 请看下 @_user_2 提的问题", MentionedBot: true, Mentions: []channeltypes.Mention{{Key: "@_user_1", OpenID: "ou-bot", Name: "助手", IsBot: true}, {Key: "@_user_2", OpenID: "ou-bob", Name: "Bob"}}}
	event, err := normalizeSDKMessage("feishu", "tenant-1", message)
	if err != nil || event.ChatType != ChatTypeGroup || !event.MentionedBot || event.MentionAll {
		t.Fatalf("event=%#v err=%v", event, err)
	}
	if event.Text != "请看下 @_user_2 提的问题" {
		t.Fatalf("text=%q", event.Text)
	}
	if len(event.Mentions) != 2 || !event.Mentions[0].IsBot || event.Mentions[0].ExternalID != "ou-bot" || event.Mentions[1].Name != "Bob" {
		t.Fatalf("mentions=%#v", event.Mentions)
	}
	if event.ExternalThreadID != "message-1" {
		t.Fatalf("top-level group message must be its own thread root: %q", event.ExternalThreadID)
	}
	// Without a bot mention the text is left untouched.
	plain, err := normalizeSDKMessage("feishu", "tenant-1", &channeltypes.NormalizedMessage{EventID: "event-2", MessageID: "message-2", ChatID: "group-1", ChatType: "group", UserID: "ou-alice", Content: "@_user_1 谢谢", Mentions: []channeltypes.Mention{{Key: "@_user_1", OpenID: "ou-bob"}}})
	if err != nil || plain.MentionedBot || plain.Text != "@_user_1 谢谢" {
		t.Fatalf("plain=%#v err=%v", plain, err)
	}
}

func TestNormalizeSDKMessageMarksAttachmentsUnsupportedWithoutInventingText(t *testing.T) {
	event, err := normalizeSDKMessage("lark", "tenant-1", &channeltypes.NormalizedMessage{EventID: "event-1", MessageID: "message-1", ChatID: "chat-1", ChatType: "p2p", UserID: "ou-1", RawContentType: "image", Content: `{"image_key":"img"}`})
	if err != nil || !event.UnsupportedContent || event.Text != "" {
		t.Fatalf("event=%#v err=%v", event, err)
	}
}

func TestSDKAdapterAcksTheAcceptedMessageAndReportsFailuresInThread(t *testing.T) {
	adapter, transport, payload := sdkDeliveryFixture(t)
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, OutboxKindTurnAccepted, payload)); err != nil || transport.sent.ReplyMessageID != "message-7" || transport.sent.Markdown != "已收到，正在处理。" {
		t.Fatalf("ack sent=%#v err=%v", transport.sent, err)
	}
	payload.ExternalMessageID = ""
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, OutboxKindTurnAccepted, payload)); err != nil || transport.sent.ReplyMessageID != "root-1" {
		t.Fatalf("legacy ack sent=%#v err=%v", transport.sent, err)
	}
	payload.Text = "任务执行失败：超时"
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, OutboxKindTurnFailed, payload)); err != nil || transport.sent.ReplyMessageID != "root-1" || transport.sent.Markdown != "任务执行失败：超时" {
		t.Fatalf("failure sent=%#v err=%v", transport.sent, err)
	}
	payload.Text = "x"
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, "unknown", payload)); err == nil {
		t.Fatal("unknown kind must not be delivered")
	}
}

func TestSDKSafetyConfigDeliversEveryMessageIndividually(t *testing.T) {
	safety := sdkSafetyConfig()
	defaults := channeltypes.DefaultChannelConfig().Safety
	if safety.Batch.MaxMessages != 1 || safety.Batch.DelayMs != 0 {
		t.Fatalf("batching is still enabled: %#v", safety.Batch)
	}
	if safety.Dedup != defaults.Dedup || safety.StaleMessageWindowMs != defaults.StaleMessageWindowMs {
		t.Fatalf("dedup or stale window defaults were changed: %#v", safety)
	}
}

func TestNormalizeSDKMessageKeepsBareGroupMentionAndRejectsEmptyDirectText(t *testing.T) {
	bare, err := normalizeSDKMessage("feishu", "tenant-1", &channeltypes.NormalizedMessage{EventID: "event-1", MessageID: "message-1", ChatID: "group-1", ChatType: "group", UserID: "ou-alice", Content: "@_user_1 ", MentionedBot: true, Mentions: []channeltypes.Mention{{Key: "@_user_1", OpenID: "ou-bot", IsBot: true}}})
	if err != nil || bare.Text != "" || !bare.MentionedBot || bare.ChatType != ChatTypeGroup {
		t.Fatalf("bare mention=%#v err=%v", bare, err)
	}
	if _, err = normalizeSDKMessage("feishu", "tenant-1", &channeltypes.NormalizedMessage{EventID: "event-2", MessageID: "message-2", ChatID: "chat-1", ChatType: "p2p", UserID: "ou-alice", Content: "  "}); err == nil {
		t.Fatal("empty direct text must stay invalid")
	}
	if _, err = normalizeSDKMessage("feishu", "tenant-1", &channeltypes.NormalizedMessage{EventID: "event-3", MessageID: "message-3", ChatID: "group-1", ChatType: "group", UserID: "ou-alice", Content: "  "}); err == nil {
		t.Fatal("empty un-mentioned group text must stay invalid")
	}
}

func TestSDKAdapterAnswersRejectedMessageDirectly(t *testing.T) {
	adapter, transport, payload := sdkDeliveryFixture(t)
	payload.ExternalMessageID, payload.Text = "message-9", "请在 @ 我之后写明需要处理的内容。"
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, OutboxKindTurnRejected, payload)); err != nil || transport.sent.ReplyMessageID != "message-9" || transport.sent.Markdown != "请在 @ 我之后写明需要处理的内容。" {
		t.Fatalf("rejected sent=%#v err=%v", transport.sent, err)
	}
	payload.Text = "任务提交失败，请稍后重试。"
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, OutboxKindTurnFailed, payload)); err != nil || transport.sent.ReplyMessageID != "message-9" {
		t.Fatalf("submit failure sent=%#v err=%v", transport.sent, err)
	}
}

// "@_user_1" is a prefix of "@_user_10": stripping the bot placeholder must be
// token-exact so the other mention keeps its key.
func TestNormalizeSDKMessageStripsBotPlaceholderTokenExact(t *testing.T) {
	message := &channeltypes.NormalizedMessage{EventID: "event-1", MessageID: "message-1", ChatID: "group-1", ChatType: "group", UserID: "ou-alice", Content: "@_user_1 请 @_user_10 看下 @_user_1", MentionedBot: true, Mentions: []channeltypes.Mention{{Key: "@_user_1", OpenID: "ou-bot", Name: "助手", IsBot: true}, {Key: "@_user_10", OpenID: "ou-bob", Name: "Bob"}}}
	event, err := normalizeSDKMessage("feishu", "tenant-1", message)
	if err != nil {
		t.Fatal(err)
	}
	if event.Text != "请 @_user_10 看下" {
		t.Fatalf("text=%q", event.Text)
	}
	// The longer key is the bot: the shorter one must survive.
	reversed := &channeltypes.NormalizedMessage{EventID: "event-2", MessageID: "message-2", ChatID: "group-1", ChatType: "group", UserID: "ou-alice", Content: "@_user_10 请 @_user_1 看下", MentionedBot: true, Mentions: []channeltypes.Mention{{Key: "@_user_10", OpenID: "ou-bot", IsBot: true}, {Key: "@_user_1", OpenID: "ou-bob"}}}
	event, err = normalizeSDKMessage("feishu", "tenant-1", reversed)
	if err != nil || event.Text != "请 @_user_1 看下" {
		t.Fatalf("text=%q err=%v", event.Text, err)
	}
	for _, tc := range []struct{ text, key, want string }{
		{"@_user_1@_user_1", "@_user_1", ""},
		{"@_user_1,@_user_12", "@_user_1", ",@_user_12"},
		{"x", "", "x"},
	} {
		if got := stripMentionPlaceholder(tc.text, tc.key); got != tc.want {
			t.Fatalf("strip(%q,%q)=%q want %q", tc.text, tc.key, got, tc.want)
		}
	}
}

// cardTransportStub records every Send and hands back a message id, so the
// test can prove the card is created exactly once.
type cardTransportStub struct {
	sends []*channeltypes.SendInput
}

func (*cardTransportStub) OnMessage(func(context.Context, *channeltypes.NormalizedMessage) error) {}
func (*cardTransportStub) Start(context.Context) error                                            { return nil }
func (*cardTransportStub) Stop(context.Context) error                                             { return nil }
func (stub *cardTransportStub) Send(_ context.Context, input *channeltypes.SendInput) (*channeltypes.SendResult, error) {
	stub.sends = append(stub.sends, input)
	return &channeltypes.SendResult{MessageID: "om-card-1"}, nil
}

type cardPatcherStub struct{ patches []string }

func (stub *cardPatcherStub) PatchCard(_ context.Context, messageID, card string) error {
	stub.patches = append(stub.patches, messageID+"|"+card)
	return nil
}

type cardCreatorStub struct{ replyTo, uuid string }

func (stub *cardCreatorStub) CreateCard(_ context.Context, replyTo, _ string, uuid string) (string, error) {
	stub.replyTo, stub.uuid = replyTo, uuid
	return "om-card-uuid", nil
}

type progressCardStoreStub struct{ messages map[ProgressKey]string }

func (store *progressCardStoreStub) ProgressCardMessageID(_ context.Context, key ProgressKey) (string, error) {
	if messageID := store.messages[key]; messageID != "" {
		return messageID, nil
	}
	return "", imgateway.ErrNotFound
}

func (store *progressCardStoreStub) RecordProgressCardMessageID(_ context.Context, key ProgressKey, messageID string, _ time.Time) error {
	if store.messages == nil {
		store.messages = make(map[ProgressKey]string)
	}
	store.messages[key] = messageID
	return nil
}

func progressOutbox(t *testing.T, card ProgressCard) Outbox {
	t.Helper()
	payload, err := json.Marshal(outboxPayload{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ExternalThreadID: "root-1", ExternalMessageID: "message-7",
		ConversationID: "conversation-1", TurnID: "turn-1", Card: &card, Sequence: 7})
	if err != nil {
		t.Fatal(err)
	}
	return Outbox{ID: "progress:lark:tenant-a:turn-1", DedupeKey: "progress:lark:tenant-a:turn-1", Kind: OutboxKindProgress, Payload: payload}
}

// The first delivery posts the card into the thread root; every later delivery
// patches that same message instead of posting again.
func TestSDKAdapterPostsProgressCardOnceThenPatchesIt(t *testing.T) {
	transport := &cardTransportStub{}
	patcher := &cardPatcherStub{}
	repository := &progressCardStoreStub{}
	adapter := &SDKAdapter{config: SDKConfig{ThreadPolicy: func(context.Context, string, string, string, string) (bool, error) { return true, nil }}, transport: transport, cards: repository, patcher: patcher}
	key := ProgressKey{Provider: "lark", TenantID: "tenant-a", TurnID: "turn-1"}
	snapshot := ProgressCard{AssistantName: "助手", TurnStatus: "running", Items: []ChecklistItem{{Text: "第一步", Status: ChecklistInProgress}}}
	if err := adapter.sendProgressCard(t.Context(), outboxPayload{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ExternalThreadID: "root-1", TurnID: "turn-1", Card: &snapshot}); err != nil {
		t.Fatal(err)
	}
	if len(transport.sends) != 1 || transport.sends[0].MsgType != "interactive" || transport.sends[0].ReplyMessageID != "root-1" || transport.sends[0].Card == "" || transport.sends[0].Markdown != "" {
		t.Fatalf("sends=%#v", transport.sends)
	}
	if !strings.Contains(transport.sends[0].Card, "第一步") {
		t.Fatalf("card=%s", transport.sends[0].Card)
	}
	recorded, err := repository.ProgressCardMessageID(t.Context(), key)
	if err != nil || recorded != "om-card-1" {
		t.Fatalf("recorded=%q err=%v", recorded, err)
	}
	final := snapshot
	final.TurnStatus, final.Items = "succeeded", []ChecklistItem{{Text: "第一步", Status: ChecklistCompleted}}
	if err = adapter.sendProgressCard(t.Context(), outboxPayload{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ExternalThreadID: "root-1", TurnID: "turn-1", Card: &final}); err != nil {
		t.Fatal(err)
	}
	if len(transport.sends) != 1 {
		t.Fatalf("a second card was posted: %#v", transport.sends)
	}
	if len(patcher.patches) != 1 || !strings.HasPrefix(patcher.patches[0], "om-card-1|") || !strings.Contains(patcher.patches[0], "已完成") {
		t.Fatalf("patches=%#v", patcher.patches)
	}
	// Without a card store the row is refused: a progress row must never be
	// delivered as an extra text message.
	bare := &SDKAdapter{transport: transport}
	if err = bare.sendProgressCard(t.Context(), outboxPayload{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ExternalThreadID: "root-1", TurnID: "turn-1", Card: &final}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing card store error = %v", err)
	}
}

func TestRenderProgressCardUsesMarkersAndStaysPatchable(t *testing.T) {
	raw, err := RenderProgressCard(ProgressCard{AssistantName: "客服助手", TurnStatus: "running",
		Items:       []ChecklistItem{{Text: "读取 *需求*", Status: ChecklistCompleted}, {Text: "写补丁", Status: ChecklistInProgress}, {Text: "跑测试", Status: imgateway.ChecklistPending}},
		CurrentTool: "执行 go test", ElapsedSeconds: 95})
	if err != nil {
		t.Fatal(err)
	}
	var card struct {
		Schema string `json:"schema"`
		Config struct {
			UpdateMulti bool `json:"update_multi"`
		} `json:"config"`
		Header struct {
			Template string `json:"template"`
			Title    struct {
				Content string `json:"content"`
			} `json:"title"`
		} `json:"header"`
		Body struct {
			Elements []struct {
				Tag     string `json:"tag"`
				Content string `json:"content"`
			} `json:"elements"`
		} `json:"body"`
	}
	if err = json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatal(err)
	}
	if !card.Config.UpdateMulti || card.Header.Template != cardHeaderRunning || card.Header.Title.Content != "客服助手 · 处理中" || card.Schema != "2.0" {
		t.Fatalf("card=%#v", card)
	}
	checklist := card.Body.Elements[0].Content
	if !strings.Contains(checklist, markerCompleted+" 读取 \\*需求\\*") || !strings.Contains(checklist, markerInProgress+" 写补丁") || !strings.Contains(checklist, markerPending+" 跑测试") {
		t.Fatalf("checklist=%q", checklist)
	}
	if !strings.Contains(raw, "执行 go test") || !strings.Contains(raw, "1 分 35 秒") {
		t.Fatalf("card=%s", raw)
	}
	failed, err := RenderProgressCard(ProgressCard{TurnStatus: "failed", FailureText: "任务执行失败：超时"})
	if err != nil || !strings.Contains(failed, `"template":"`+cardHeaderFailed+`"`) || !strings.Contains(failed, cardTitle(ProgressCard{TurnStatus: "failed"})) {
		t.Fatalf("failed card=%s err=%v", failed, err)
	}
}

func TestSDKAdapterCreatesProgressCardWithStableOfficialUUID(t *testing.T) {
	creator := &cardCreatorStub{}
	adapter := &SDKAdapter{creator: creator}
	id, err := adapter.createProgressCard(t.Context(), outboxPayload{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalThreadID: "root-1", TurnID: "turn-1"}, `{}`)
	if err != nil || id != "om-card-uuid" || creator.replyTo != "root-1" || creator.uuid != "progress:lark:tenant-a:turn-1" {
		t.Fatalf("id=%q creator=%#v err=%v", id, creator, err)
	}
}

func TestSDKAdapterRequiresChatAndTextForGroupNotices(t *testing.T) {
	adapter, _, payload := sdkDeliveryFixture(t)
	payload.ConversationID, payload.TurnID, payload.ExternalMessageID, payload.ExternalThreadID = "", "", "", ""
	payload.Text = "流程「日报」已完成"
	// The chat id and the text stay mandatory: an empty reply target must not
	// turn a missing chat into a broadcast.
	if err := adapter.SendOutbox(t.Context(), Outbox{Kind: OutboxKindFlowCompleted, Payload: []byte(`{"text":"摘要"}`)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	if err := adapter.SendOutbox(t.Context(), Outbox{Kind: OutboxKindFlowCompleted, Payload: []byte(`{"externalChatId":"group-1"}`)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	// 已退役的例行任务通知不再发送。
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, "routine.completed", payload)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a retired routine notice was sent: %v", err)
	}
	// A Turn-anchored kind keeps its reply-target guard.
	if err := adapter.SendOutbox(t.Context(), Outbox{Kind: OutboxKindAssistantReply, Payload: []byte(`{"externalChatId":"group-1","text":"摘要"}`)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	// 已退役的助手 Run 通知不再发送。
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, "run.completed", payload)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a retired run notice was sent: %v", err)
	}
}

// 两个应用各自去掉自己的 @，仍必须保留相同供应商原文用于共享群幂等。
func TestNormalizeSharedMessagePreservesOriginalAcrossBots(t *testing.T) {
	const raw = "@_user_1 请和 @_user_2 一起检查"
	var events []imgateway.InboundEvent
	for _, own := range []string{"ou-first", "ou-second"} {
		message := &channeltypes.NormalizedMessage{EventID: "event", MessageID: "shared-message", ChatID: "group", ChatType: "group", UserID: "human", Content: raw, MentionedBot: true, Mentions: []channeltypes.Mention{{Key: "@_user_1", OpenID: "ou-first", IsBot: own == "ou-first"}, {Key: "@_user_2", OpenID: "ou-second", IsBot: own == "ou-second"}}}
		event, err := normalizeSDKMessage("feishu", "tenant", message)
		if err != nil || event.RawText != raw {
			t.Fatalf("lost original: %+v %v", event, err)
		}
		events = append(events, event)
	}
	if events[0].Text == events[1].Text {
		t.Fatalf("fixture did not exercise per-bot stripping: %q", events[0].Text)
	}
}

type flowPostStub struct {
	receiveType, receiveID, text, uuid string
	calls                              int
}

func (stub *flowPostStub) Post(_ context.Context, receiveType, receiveID, text, uuid string) error {
	stub.calls++
	stub.receiveType, stub.receiveID, stub.text, stub.uuid = receiveType, receiveID, text, uuid
	return nil
}

// 编排结果不回复成员消息，也不走 channel.Send。发送前复核失败时不发送。
func TestSDKAdapterPostsFlowCompletionAsNewGroupMessage(t *testing.T) {
	adapter, transport, payload := sdkDeliveryFixture(t)
	poster := &flowPostStub{}
	adapter.flow = poster
	payload.ConversationID, payload.TurnID, payload.ExternalMessageID, payload.ExternalThreadID = "", "", "", ""
	payload.RunID, payload.Text = "run-1", "流程「日报」已完成"
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil ||
		transport.sent != nil || poster.receiveType != "chat_id" || poster.receiveID != "group-1" || poster.text != "流程「日报」已完成" || poster.uuid == "" {
		t.Fatalf("poster=%#v sent=%#v err=%v", poster, transport.sent, err)
	}
	if poster.uuid != flowMessageUUID(payload.Provider, payload.TenantID, payload.RunID) {
		t.Fatalf("uuid=%s", poster.uuid)
	}
	adapter.config.AuthorizeDelivery = func(context.Context, imgateway.Outbox) error { return imgateway.ErrForbidden }
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); !errors.Is(err, imgateway.ErrForbidden) || poster.calls != 1 {
		t.Fatalf("calls=%d err=%v", poster.calls, err)
	}
}

func TestFlowSendErrorNamesRecipientCodes(t *testing.T) {
	for code, phrase := range map[int]string{230013: "收件人不在机器人可用范围内", 230053: "收件人已屏蔽机器人", 230038: "收件人与机器人不在同一企业"} {
		err := flowSendError(code)
		if err == nil || !strings.Contains(err.Error(), phrase) || !strings.Contains(err.Error(), fmt.Sprint(code)) {
			t.Fatal(code, err)
		}
	}
}
