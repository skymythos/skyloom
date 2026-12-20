package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/channel/normalize"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

const (
	roleAppID   = "cli_role_app"
	roleScope   = "tenant-a"
	roleBotOpen = "ou_role_bot"
)

func testRoleIngress() imgateway.RoleIngress {
	return imgateway.RoleIngress{ConnectionID: "conn-1", ManagedAgentID: "role-bot-1", ExternalScope: roleScope, ExternalBotID: roleBotOpen, BindingGeneration: 3}
}

// roleEvent 描述一个 im.message.receive_v1 事件的真实字段。JSON 形状与飞书长连接
// 推送一致（schema 2.0、header、event.sender、event.message），由官方 SDK 的类型
// 反序列化和 normalize.ParseMessage 处理，而不是手工拼 NormalizedMessage。
type roleEvent struct {
	eventID, messageID, chatID, chatType, content string
	appID, headerTenant, senderTenant, senderType string
	openID, unionID, userID                       string
	mentions                                      string
	rootID                                        string
}

func humanEvent(id string) roleEvent {
	return roleEvent{eventID: "event-" + id, messageID: "om_" + id, chatID: "oc_chat", chatType: "p2p", content: "hello", appID: roleAppID, headerTenant: roleScope, senderTenant: roleScope, senderType: "user", openID: "ou_alice", unionID: "on_alice", userID: "u_alice", mentions: "[]"}
}

func (spec roleEvent) body() []byte {
	now := fmt.Sprint(time.Now().UnixMilli())
	text, _ := json.Marshal(map[string]string{"text": spec.content})
	return []byte(fmt.Sprintf(`{"schema":"2.0","header":{"event_id":%q,"event_type":"im.message.receive_v1","create_time":%q,"token":"","app_id":%q,"tenant_key":%q},"event":{"sender":{"sender_id":{"union_id":%q,"user_id":%q,"open_id":%q},"sender_type":%q,"tenant_key":%q},"message":{"message_id":%q,"root_id":%q,"create_time":%q,"chat_id":%q,"chat_type":%q,"message_type":"text","content":%q,"mentions":%s}}}`,
		spec.eventID, now, spec.appID, spec.headerTenant, spec.unionID, spec.userID, spec.openID, spec.senderType, spec.senderTenant, spec.messageID, spec.rootID, now, spec.chatID, spec.chatType, string(text), spec.mentions))
}

// normalized 走官方 SDK 的解析路径，得到与生产回调完全相同的 RawEvent 形状。
func (spec roleEvent) normalized(t *testing.T) *channeltypes.NormalizedMessage {
	t.Helper()
	raw := &larkim.P2MessageReceiveV1{}
	if err := json.Unmarshal(spec.body(), raw); err != nil {
		t.Fatal(err)
	}
	message := normalize.ParseMessage(raw)
	if message == nil {
		t.Fatal("official SDK produced no message")
	}
	return message
}

// roleTransport 是不打开网络的官方 Channel 替身：可编排 Bot 身份读取结果，并记录
// 启动/停止次数。它遵守官方 ws.Client 的生命周期：Start 同步阻塞到连接结束
// （ctx 取消或 Stop），返回即表示连接已结束，而不是“异步启动已受理”。
type roleTransport struct {
	handler  func(context.Context, *channeltypes.NormalizedMessage) error
	identity *channeltypes.BotIdentity
	reads    atomic.Int32
	starts   atomic.Int32
	stops    atomic.Int32
	running  chan struct{}
	sends    atomic.Int32
	// readEntered/readRelease 让测试把身份读取停在进行中；ctx 取消时读取返回 nil。
	readEntered chan struct{}
	readRelease chan struct{}
	// stopEntered/stopRelease 让测试把 transport.Stop 停在进行中。
	stopEntered chan struct{}
	stopRelease chan struct{}

	mu     sync.Mutex
	stopCh chan struct{}
}

func (transport *roleTransport) OnMessage(handler func(context.Context, *channeltypes.NormalizedMessage) error) {
	transport.handler = handler
}
func (transport *roleTransport) GetBotIdentity(ctx context.Context) *channeltypes.BotIdentity {
	transport.reads.Add(1)
	if transport.readEntered != nil {
		transport.readEntered <- struct{}{}
		select {
		case <-transport.readRelease:
		case <-ctx.Done():
			return nil
		}
	}
	return transport.identity
}
func (transport *roleTransport) Start(ctx context.Context) error {
	stop := make(chan struct{})
	transport.mu.Lock()
	transport.stopCh = stop
	running := transport.running
	transport.mu.Unlock()
	transport.starts.Add(1)
	if running != nil {
		select {
		case running <- struct{}{}:
		default:
		}
	}
	select {
	case <-ctx.Done():
	case <-stop:
	}
	return nil
}
func (transport *roleTransport) Stop(context.Context) error {
	transport.stops.Add(1)
	if transport.stopEntered != nil {
		transport.stopEntered <- struct{}{}
		<-transport.stopRelease
	}
	transport.mu.Lock()
	defer transport.mu.Unlock()
	if transport.stopCh != nil {
		close(transport.stopCh)
		transport.stopCh = nil
	}
	return nil
}
func (transport *roleTransport) Send(context.Context, *channeltypes.SendInput) (*channeltypes.SendResult, error) {
	transport.sends.Add(1)
	return &channeltypes.SendResult{MessageID: "sent-1"}, nil
}

type roleHarness struct {
	adapter   *SDKAdapter
	transport *roleTransport
	hooks     int
	inbound   []imgateway.InboundEvent
	done      chan error
}

func newRoleHarness(t *testing.T, identity *channeltypes.BotIdentity) *roleHarness {
	t.Helper()
	harness := &roleHarness{transport: &roleTransport{identity: identity, running: make(chan struct{}, 1)}}
	adapter, err := newSDKAdapter(SDKConfig{
		Provider: "lark", TenantID: roleScope, AppID: roleAppID, RoleIngress: testRoleIngress(),
		InboundHook: func(_ context.Context, event imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
			harness.hooks++
			return event, false, nil
		},
		HandleInbound: func(_ context.Context, event imgateway.InboundEvent) error {
			harness.inbound = append(harness.inbound, event)
			return nil
		},
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
	}, harness.transport)
	if err != nil {
		t.Fatal(err)
	}
	harness.adapter = adapter
	return harness
}

// start 在后台运行适配器（官方 Start 同步阻塞），等到传输层真正进入运行期才返回；
// 测试结束时取消并等待 Start 退出。
func (harness *roleHarness) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- harness.adapter.Start(ctx) }()
	select {
	case <-harness.transport.running:
	case err := <-done:
		cancel()
		t.Fatalf("Start returned before the transport was running: %v", err)
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("transport did not start")
	}
	harness.done = done
	t.Cleanup(func() { cancel(); <-done })
}

func matchingBot() *channeltypes.BotIdentity {
	return &channeltypes.BotIdentity{OpenID: roleBotOpen, Name: "Role Bot", ActivateStatus: 2}
}

func TestRoleAdapterInjectsTrustedIdentityFromRealSDKEventShape(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.start(t)
	if harness.transport.reads.Load() != 1 || harness.transport.starts.Load() != 1 {
		t.Fatalf("the Bot identity must be read once before the transport starts: reads=%d starts=%d", harness.transport.reads.Load(), harness.transport.starts.Load())
	}
	if err := harness.transport.handler(t.Context(), humanEvent("1").normalized(t)); err != nil {
		t.Fatal(err)
	}
	if harness.hooks != 1 || len(harness.inbound) != 1 {
		t.Fatalf("hooks=%d inbound=%d", harness.hooks, len(harness.inbound))
	}
	event := harness.inbound[0]
	if event.RoleIngress() != testRoleIngress() || event.ReceiverExternalBotID != roleBotOpen || event.SenderKind != imgateway.SenderKindUser {
		t.Fatalf("trusted identity was not injected: %#v", event)
	}
	if event.SenderOpenID != "ou_alice" || event.SenderUnionID != "on_alice" || event.SenderUserID != "u_alice" || event.SenderExternalID != "ou_alice" || event.SenderTenantKey != roleScope {
		t.Fatalf("sender identity namespaces: open=%q union=%q user=%q external=%q tenant=%q", event.SenderOpenID, event.SenderUnionID, event.SenderUserID, event.SenderExternalID, event.SenderTenantKey)
	}
	if event.Provider != "lark" || event.TenantID != roleScope || event.ExternalMessageID != "om_1" || event.Text != "hello" || event.ChatType != imgateway.ChatTypeDirect || !event.Valid() {
		t.Fatalf("event=%#v", event)
	}
}

func TestRoleAdapterOnlyReportsPresentSenderIdentities(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.start(t)
	spec := humanEvent("open-only")
	spec.unionID, spec.userID = "", ""
	if err := harness.transport.handler(t.Context(), spec.normalized(t)); err != nil {
		t.Fatal(err)
	}
	event := harness.inbound[0]
	if event.SenderOpenID != "ou_alice" || event.SenderUnionID != "" || event.SenderUserID != "" {
		t.Fatalf("absent identifiers must stay empty: %#v", event)
	}
}

func TestRoleAdapterIgnoresConnectionIdentityForgedInMessageBody(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.start(t)
	spec := humanEvent("forged")
	spec.content = `{"connectionId":"evil","connection_id":"evil","roleBotId":"evil","receiverExternalBotId":"ou_evil","bindingGeneration":99,"senderKind":"bot"}`
	if err := harness.transport.handler(t.Context(), spec.normalized(t)); err != nil {
		t.Fatal(err)
	}
	event := harness.inbound[0]
	if event.RoleIngress() != testRoleIngress() || event.SenderKind != imgateway.SenderKindUser {
		t.Fatalf("body content influenced trusted identity: %#v", event.RoleIngress())
	}
	if !strings.Contains(event.Text, "evil") {
		t.Fatalf("the forged text is only untrusted user text: %q", event.Text)
	}
}

func TestRoleAdapterDropsNonHumanAndSelfSendersBeforeAnyHook(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*roleEvent)
	}{
		{"bot sender", func(e *roleEvent) { e.senderType = "bot" }},
		{"app sender", func(e *roleEvent) { e.senderType = "app" }},
		{"empty sender type", func(e *roleEvent) { e.senderType = "" }},
		{"unknown sender type", func(e *roleEvent) { e.senderType = "assistant" }},
		{"upper-case user is not the documented value", func(e *roleEvent) { e.senderType = "USER" }},
		{"own bot even when typed user", func(e *roleEvent) { e.openID = roleBotOpen }},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newRoleHarness(t, matchingBot())
			harness.start(t)
			spec := humanEvent("drop")
			test.mutate(&spec)
			err := harness.transport.handler(t.Context(), spec.normalized(t))
			if err != nil || harness.hooks != 0 || len(harness.inbound) != 0 {
				t.Fatalf("must be dropped silently before hooks: err=%v hooks=%d inbound=%d", err, harness.hooks, len(harness.inbound))
			}
		})
	}
}

func TestRoleAdapterRejectsForeignAppBeforeAnyHook(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*roleEvent)
	}{
		{"other app", func(e *roleEvent) { e.appID = "cli_other_app" }},
		{"missing app", func(e *roleEvent) { e.appID = "" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newRoleHarness(t, matchingBot())
			harness.start(t)
			spec := humanEvent("foreign")
			test.mutate(&spec)
			err := harness.transport.handler(t.Context(), spec.normalized(t))
			if !errors.Is(err, imgateway.ErrForbidden) || harness.hooks != 0 || len(harness.inbound) != 0 {
				t.Fatalf("err=%v hooks=%d inbound=%d", err, harness.hooks, len(harness.inbound))
			}
		})
	}
}

func TestRoleAdapterRejectsMessagesWithoutProvableRawEvent(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.start(t)
	// 缺原始事件、缺 header、缺 sender：无法证明 App/发送者类型，一律拒绝。
	plain := humanEvent("plain").normalized(t)
	plain.RawEvent = nil
	noHeader := humanEvent("no-header").normalized(t)
	noHeader.RawEvent.(*larkim.P2MessageReceiveV1).EventV2Base = nil
	noSender := humanEvent("no-sender").normalized(t)
	noSender.RawEvent.(*larkim.P2MessageReceiveV1).Event.Sender = nil
	for name, message := range map[string]*channeltypes.NormalizedMessage{"no raw event": plain, "no header": noHeader, "no sender": noSender} {
		if err := harness.transport.handler(t.Context(), message); !errors.Is(err, imgateway.ErrForbidden) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
	if harness.hooks != 0 || len(harness.inbound) != 0 {
		t.Fatalf("hooks=%d inbound=%d", harness.hooks, len(harness.inbound))
	}
}

func TestRoleAdapterRefusesSenderWithoutOpenID(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.start(t)
	spec := humanEvent("union-only")
	spec.openID, spec.userID = "", ""
	if err := harness.transport.handler(t.Context(), spec.normalized(t)); !errors.Is(err, imgateway.ErrInvalid) || harness.hooks != 0 {
		t.Fatalf("a sender the App-scoped namespace cannot name must not be accepted: err=%v hooks=%d", err, harness.hooks)
	}
}

func TestRoleAdapterDetectsBotMentionFromFrozenIdentityNotSDKFlags(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.start(t)
	spec := humanEvent("mention")
	spec.chatType, spec.content = "group", "@_user_1 请看 @_user_2"
	spec.mentions = fmt.Sprintf(`[{"key":"@_user_1","id":{"union_id":"","user_id":"","open_id":%q},"name":"Role Bot","tenant_key":%q},{"key":"@_user_2","id":{"union_id":"","user_id":"","open_id":"ou_bob"},"name":"Bob","tenant_key":%q}]`, roleBotOpen, roleScope, roleScope)
	message := spec.normalized(t)
	// 官方 SDK 只有读到 Bot 身份才会设置这些标记；即使它们缺失或被伪造，结果也只由冻结身份决定。
	message.MentionedBot = false
	for index := range message.Mentions {
		message.Mentions[index].IsBot = index == 1
	}
	if err := harness.transport.handler(t.Context(), message); err != nil {
		t.Fatal(err)
	}
	event := harness.inbound[0]
	if !event.MentionedBot || !event.Mentions[0].IsBot || event.Mentions[1].IsBot || event.Text != "请看 @_user_2" {
		t.Fatalf("mentioned=%v mentions=%#v text=%q", event.MentionedBot, event.Mentions, event.Text)
	}
	if event.ExternalThreadID != "om_mention" || event.ChatType != imgateway.ChatTypeGroup {
		t.Fatalf("event=%#v", event)
	}
}

func TestRoleAdapterBotIdentityFailuresNeverGoOnline(t *testing.T) {
	for _, test := range []struct {
		name     string
		identity *channeltypes.BotIdentity
	}{
		{"unreadable", nil},
		{"empty open id", &channeltypes.BotIdentity{Name: "Role Bot"}},
		{"different bot", &channeltypes.BotIdentity{OpenID: "ou_other_bot"}},
		{"case differs", &channeltypes.BotIdentity{OpenID: strings.ToUpper(roleBotOpen)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newRoleHarness(t, test.identity)
			if err := harness.adapter.Start(t.Context()); !errors.Is(err, imgateway.ErrIdentityUnverified) {
				t.Fatalf("Start err=%v", err)
			}
			if harness.transport.starts.Load() != 0 {
				t.Fatal("the transport must not connect before the Bot identity is verified")
			}
			// 即使有事件抵达（例如上层误用），入站门仍然关闭。
			if err := harness.transport.handler(t.Context(), humanEvent("early").normalized(t)); !errors.Is(err, imgateway.ErrIdentityUnverified) || harness.hooks != 0 || len(harness.inbound) != 0 {
				t.Fatalf("unverified adapter accepted inbound: err=%v hooks=%d", err, harness.hooks)
			}
			if harness.adapter.connectedReportAllowed() {
				t.Fatal("an unverified role connection must not be reported connected")
			}
		})
	}
}

func TestRoleAdapterStaysClosedBeforeStartAndAfterStop(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	if err := harness.transport.handler(t.Context(), humanEvent("before").normalized(t)); !errors.Is(err, imgateway.ErrIdentityUnverified) {
		t.Fatalf("before Start err=%v", err)
	}
	harness.start(t)
	if !harness.adapter.connectedReportAllowed() {
		t.Fatal("a verified connection may be reported connected")
	}
	if err := harness.adapter.Stop(t.Context()); err != nil || harness.transport.stops.Load() != 1 {
		t.Fatalf("stop err=%v stops=%d", err, harness.transport.stops.Load())
	}
	if err := harness.transport.handler(t.Context(), humanEvent("after").normalized(t)); !errors.Is(err, imgateway.ErrIdentityUnverified) || len(harness.inbound) != 0 {
		t.Fatalf("after Stop err=%v inbound=%d", err, len(harness.inbound))
	}
	// Stop 永久封闭该 adapter；重连要由 factory 创建新实例，不读取身份也不启动传输层。
	reads, starts := harness.transport.reads.Load(), harness.transport.starts.Load()
	if err := harness.adapter.Start(t.Context()); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("Start after Stop err=%v", err)
	}
	if harness.transport.reads.Load() != reads || harness.transport.starts.Load() != starts {
		t.Fatal("a closed adapter read the identity or restarted the transport")
	}
}

func TestRoleAdapterConfigurationIsValidatedCompletely(t *testing.T) {
	base := func() SDKConfig {
		return SDKConfig{Provider: "lark", TenantID: roleScope, AppID: roleAppID, RoleIngress: testRoleIngress(), HandleInbound: func(context.Context, imgateway.InboundEvent) error { return nil }, AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil }}
	}
	if _, err := newSDKAdapter(base(), &roleTransport{}); err != nil {
		t.Fatalf("complete role config rejected: %v", err)
	}
	for name, mutate := range map[string]func(*SDKConfig){
		"missing connection":   func(c *SDKConfig) { c.RoleIngress.ConnectionID = "" },
		"missing role bot":     func(c *SDKConfig) { c.RoleIngress.ManagedAgentID = "" },
		"missing scope":        func(c *SDKConfig) { c.RoleIngress.ExternalScope = "" },
		"missing external bot": func(c *SDKConfig) { c.RoleIngress.ExternalBotID = "" },
		"missing generation":   func(c *SDKConfig) { c.RoleIngress.BindingGeneration = 0 },
		"whitespace bot":       func(c *SDKConfig) { c.RoleIngress.ExternalBotID = "   " },
		"scope not tenant":     func(c *SDKConfig) { c.RoleIngress.ExternalScope = "tenant-b" },
		"missing app id":       func(c *SDKConfig) { c.AppID = "" },
		"actions configured":   func(c *SDKConfig) { c.Actions = actionsStub{} },
	} {
		config := base()
		mutate(&config)
		if adapter, err := newSDKAdapter(config, &roleTransport{}); !errors.Is(err, imgateway.ErrInvalid) || adapter != nil {
			t.Errorf("%s: adapter=%v err=%v", name, adapter, err)
		}
	}
	// 传输层无法读取 Bot 身份时，角色模式不能构造，而不是跳过校验。
	if _, err := newSDKAdapter(base(), &transportStub{}); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatalf("a transport that cannot read the Bot identity was accepted: %v", err)
	}
	// 官方构造路径同样拒绝半配置，不回落旧模式，也不会去连接网络。
	partial := base()
	partial.AppSecret, partial.RoleIngress = "secret", imgateway.RoleIngress{ConnectionID: "conn-1"}
	if adapter, err := NewOfficialSDKAdapter(partial); !errors.Is(err, imgateway.ErrInvalid) || adapter != nil {
		t.Fatalf("official adapter accepted a partial role config: %v", err)
	}
}

type actionsStub struct{}

func (actionsStub) HandleCardAction(context.Context, imgateway.CardActionEvent) error { return nil }

func TestRoleAdapterRejectsCardActionsEvenWhenAHandlerIsInstalledLater(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.start(t)
	called := false
	harness.adapter.SetCardActionHandler(cardActionFunc(func(context.Context, imgateway.CardActionEvent) error { called = true; return nil }))
	err := harness.adapter.handleCardAction(t.Context(), &channeltypes.CardActionEvent{ChatID: "chat", MessageID: "message", Operator: channeltypes.CardActionOperator{OpenID: "ou_alice", TenantKey: roleScope}, Action: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "reply_regenerate", "replyId": "reply"}}})
	if !errors.Is(err, imgateway.ErrForbidden) || called {
		t.Fatalf("role card action: err=%v called=%v", err, called)
	}
}

type cardActionFunc func(context.Context, imgateway.CardActionEvent) error

func (function cardActionFunc) HandleCardAction(ctx context.Context, event imgateway.CardActionEvent) error {
	return function(ctx, event)
}

func TestRoleAdapterRefusesLegacyOutboxPath(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.start(t)
	payload := outboxPayload{Provider: "lark", TenantID: roleScope, ExternalChatID: "group-1", ExternalThreadID: "root-1", ExternalMessageID: "message-7", Text: "结果", TurnID: "turn-1"}
	if err := harness.adapter.SendOutbox(t.Context(), sdkOutbox(t, "assistant.reply", payload)); !errors.Is(err, imgateway.ErrForbidden) || harness.transport.sends.Load() != 0 {
		t.Fatalf("outbox has no connection namespace and must not be usable: err=%v sent=%d", err, harness.transport.sends.Load())
	}
}

func roleReplyFixture(t *testing.T, identity *channeltypes.BotIdentity) (*roleHarness, *replyDeliveryStoreStub, *platformCardKitStub) {
	t.Helper()
	harness := newRoleHarness(t, identity)
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	harness.adapter.botReplies, harness.adapter.platformCards = store, cards
	return harness, store, cards
}

func roleReply(id string) imgateway.Reply {
	role := testRoleIngress()
	return imgateway.Reply{ID: id, Provider: "lark", TenantID: roleScope, ChatID: "oc_chat", Text: "已处理", ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
}

func TestRoleAdapterSendsOnlyRepliesFrozenToItsOwnConnection(t *testing.T) {
	harness, store, cards := roleReplyFixture(t, matchingBot())
	harness.start(t)
	if err := harness.adapter.SendBotReply(t.Context(), roleReply("reply-ok")); err != nil || len(cards.creates) != 1 || len(cards.sends) != 1 {
		t.Fatalf("matching reply: err=%v creates=%d sends=%d", err, len(cards.creates), len(cards.sends))
	}
	if len(store.replies) == 0 || store.replies[0].RoleIngress() != testRoleIngress() {
		t.Fatal("the frozen role identity must reach the delivery store for its own fencing")
	}
	for name, mutate := range map[string]func(*imgateway.Reply){
		"other connection":   func(r *imgateway.Reply) { r.ConnectionID = "conn-2" },
		"other role bot":     func(r *imgateway.Reply) { r.ManagedAgentID = "role-bot-2" },
		"other scope":        func(r *imgateway.Reply) { r.ExternalScope = "tenant-b" },
		"other external bot": func(r *imgateway.Reply) { r.ExternalBotID = "ou_other_bot" },
		"older generation":   func(r *imgateway.Reply) { r.BindingGeneration = 2 },
		"newer generation":   func(r *imgateway.Reply) { r.BindingGeneration = 4 },
		"no role identity": func(r *imgateway.Reply) {
			*r = imgateway.Reply{ID: r.ID, Provider: r.Provider, TenantID: r.TenantID, ChatID: r.ChatID, Text: r.Text}
		},
		"other tenant": func(r *imgateway.Reply) { r.TenantID = "tenant-b" },
	} {
		before := len(cards.creates)
		reply := roleReply("reply-" + strings.ReplaceAll(name, " ", "-"))
		mutate(&reply)
		if err := harness.adapter.SendBotReply(t.Context(), reply); err == nil || len(cards.creates) != before {
			t.Errorf("%s: sent to the current connection anyway: err=%v", name, err)
		} else if name != "other tenant" && !errors.Is(err, imgateway.ErrForbidden) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

func TestRoleAdapterRefusesUnverifiedOrStoppedConnectionReplies(t *testing.T) {
	harness, _, cards := roleReplyFixture(t, &channeltypes.BotIdentity{OpenID: "ou_other_bot"})
	if err := harness.adapter.Start(t.Context()); err == nil {
		t.Fatal("mismatched identity started")
	}
	if err := harness.adapter.SendBotReply(t.Context(), roleReply("unverified")); !errors.Is(err, imgateway.ErrIdentityUnverified) || len(cards.creates) != 0 {
		t.Fatalf("unverified reply: err=%v", err)
	}
	// 失败的运行同样终结该实例；用新实例验证“运行后 Stop”的回复门。
	stopped, _, stoppedCards := roleReplyFixture(t, matchingBot())
	stopped.start(t)
	if err := stopped.adapter.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := stopped.adapter.SendBotReply(t.Context(), roleReply("stopped")); !errors.Is(err, imgateway.ErrIdentityUnverified) || len(stoppedCards.creates) != 0 {
		t.Fatalf("stopped connection reply: err=%v", err)
	}
}

func TestRoleAdapterNeverRendersExecutableButtons(t *testing.T) {
	button := &imgateway.InteractionView{Title: "审核", State: "pending", Actions: []imgateway.InteractionButton{{Label: "批准", ActionToken: strings.Repeat("a", 64)}}}
	for name, mutate := range map[string]func(*imgateway.Reply){
		"interaction card": func(r *imgateway.Reply) { r.Interaction = button },
		"answer actions":   func(r *imgateway.Reply) { r.AnswerActions = true },
		"control card": func(r *imgateway.Reply) {
			r.View = &imgateway.ConversationView{Control: &imgateway.SessionControlView{}}
		},
		"question card": func(r *imgateway.Reply) {
			r.View = &imgateway.ConversationView{Question: &imgateway.UserQuestionView{}}
		},
		"task draft card":   func(r *imgateway.Reply) { r.View = &imgateway.ConversationView{TaskDraft: &imgateway.TaskDraftView{}} },
		"streaming actions": func(r *imgateway.Reply) { r.Streaming, r.AnswerActions = true, true },
	} {
		harness, _, cards := roleReplyFixture(t, matchingBot())
		harness.start(t)
		reply := roleReply("buttons")
		mutate(&reply)
		if err := harness.adapter.SendBotReply(t.Context(), reply); !errors.Is(err, imgateway.ErrForbidden) || len(cards.creates) != 0 {
			t.Errorf("%s: err=%v creates=%d", name, err, len(cards.creates))
		}
	}
	// 普通文字、流式进度和仅含摘要的回答卡不是交互，必须照常发送，且卡片里没有按钮或回调。
	for name, mutate := range map[string]func(*imgateway.Reply){
		"plain text":     func(*imgateway.Reply) {},
		"streaming text": func(r *imgateway.Reply) { r.Streaming = true },
		"answer summary": func(r *imgateway.Reply) {
			r.View = &imgateway.ConversationView{Answer: &imgateway.AnswerView{Agent: "角色", State: "completed", CanRegenerate: true}}
		},
	} {
		harness, _, cards := roleReplyFixture(t, matchingBot())
		harness.start(t)
		reply := roleReply("plain")
		mutate(&reply)
		if err := harness.adapter.SendBotReply(t.Context(), reply); err != nil || len(cards.creates) != 1 {
			t.Fatalf("%s: err=%v creates=%d", name, err, len(cards.creates))
		}
		for _, card := range append(append([]string{}, cards.creates...), cards.updates...) {
			for _, marker := range []string{`"tag":"button"`, `"callback"`, `"behaviors"`, `reply_regenerate`, `reply_followup`, `"tag":"input"`} {
				if strings.Contains(card, marker) {
					t.Errorf("%s: role card contains %s: %s", name, marker, card)
				}
			}
		}
	}
}

func TestPlatformAdapterKeepsLegacyBehaviorAndRefusesRoleReplies(t *testing.T) {
	// 零值配置的旧平台助手适配器：不要求 Bot 身份读取，回复照旧发送。
	transport := &transportStub{}
	adapter, err := newSDKAdapter(SDKConfig{Provider: "lark", TenantID: "tenant", HandleInbound: func(context.Context, imgateway.InboundEvent) error { return nil }, AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil }}, transport)
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.Start(t.Context()); err != nil {
		t.Fatalf("legacy Start must not need a Bot identity: %v", err)
	}
	store, cards := &replyDeliveryStoreStub{}, &platformCardKitStub{}
	adapter.botReplies, adapter.platformCards = store, cards
	legacy := imgateway.Reply{ID: "legacy", Provider: "lark", TenantID: "tenant", ChatID: "chat", Text: "done", AnswerActions: true}
	if err := adapter.SendBotReply(t.Context(), legacy); err != nil || len(cards.creates) != 1 || !strings.Contains(cards.creates[0], "reply_regenerate") {
		t.Fatalf("legacy platform Bot reply with answer actions regressed: err=%v", err)
	}
	role := roleReply("role")
	role.TenantID = "tenant"
	if err := adapter.SendBotReply(t.Context(), role); !errors.Is(err, imgateway.ErrForbidden) || len(cards.creates) != 1 {
		t.Fatalf("a platform Bot adapter sent a role reply: err=%v", err)
	}
	// 旧路径的入站不做角色门禁：没有 RawEvent 的消息仍按原样规范化。
	var got imgateway.InboundEvent
	adapter.config.HandleInbound = func(_ context.Context, event imgateway.InboundEvent) error { got = event; return nil }
	message := &channeltypes.NormalizedMessage{EventID: "event", MessageID: "message", ChatID: "chat", ChatType: "p2p", UserID: "ou_user", Content: "hi"}
	if err := adapter.handleMessage(t.Context(), message); err != nil || got.SenderExternalID != "ou_user" || !got.RoleIngress().IsZero() || got.SenderKind != "" {
		t.Fatalf("legacy inbound changed: err=%v event=%#v", err, got)
	}
}

// --- 真实官方 SDK 管线：dispatcher → Channel(echo 过滤/策略/去重/批处理) → 适配器 ---

type botInfoHTTP struct {
	botInfo   string
	infoCalls atomic.Int32
}

func (client *botInfoHTTP) Do(request *http.Request) (*http.Response, error) {
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	body := `{"code":0,"msg":"success"}`
	switch request.URL.Path {
	case "/open-apis/auth/v3/tenant_access_token/internal":
		body = `{"code":0,"msg":"success","tenant_access_token":"t-fixture","expire":7200}`
	case "/open-apis/bot/v3/info":
		client.infoCalls.Add(1)
		body = client.botInfo
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: header, Request: request}, nil
}

// offlineChannel 使用真实官方 Channel，仅把 Start/Stop 换成不建立 websocket 的空操作。
// Start 同官方 ws.Client 一样阻塞到 ctx 取消或 Stop。
type offlineChannel struct {
	channeltypes.Channel
	running chan struct{}
	stop    chan struct{}
}

func (channel offlineChannel) Start(ctx context.Context) error {
	select {
	case channel.running <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
	case <-channel.stop:
	}
	return nil
}
func (channel offlineChannel) Stop(context.Context) error {
	select {
	case <-channel.stop:
	default:
		close(channel.stop)
	}
	return nil
}

type sdkPipeline struct {
	adapter    *SDKAdapter
	dispatcher *dispatcher.EventDispatcher
	http       *botInfoHTTP
	hooks      atomic.Int32
	inbound    chan imgateway.InboundEvent
	offline    offlineChannel
}

func newSDKPipeline(t *testing.T, botInfo string) *sdkPipeline {
	t.Helper()
	pipeline := &sdkPipeline{http: &botInfoHTTP{botInfo: botInfo}, inbound: make(chan imgateway.InboundEvent, 8)}
	client := lark.NewClient(roleAppID, "fixture-secret", lark.WithHttpClient(pipeline.http), lark.WithOpenBaseUrl("https://open.fixture.invalid"))
	pipeline.dispatcher = dispatcher.NewEventDispatcher("", "")
	wsClient := larkws.NewClient(roleAppID, "fixture-secret", larkws.WithEventHandler(pipeline.dispatcher), larkws.WithDomain("https://open.fixture.invalid"))
	pipeline.offline = offlineChannel{Channel: newSDKChannel(client, wsClient), running: make(chan struct{}, 1), stop: make(chan struct{})}
	adapter, err := newSDKAdapter(SDKConfig{
		Provider: "lark", TenantID: roleScope, AppID: roleAppID, RoleIngress: testRoleIngress(),
		InboundHook: func(_ context.Context, event imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
			pipeline.hooks.Add(1)
			return event, false, nil
		},
		HandleInbound:     func(_ context.Context, event imgateway.InboundEvent) error { pipeline.inbound <- event; return nil },
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
	}, pipeline.offline)
	if err != nil {
		t.Fatal(err)
	}
	pipeline.adapter = adapter
	return pipeline
}

// start 后台运行适配器直到官方管线进入运行期；测试结束时取消并等待退出。
func (pipeline *sdkPipeline) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- pipeline.adapter.Start(ctx) }()
	select {
	case <-pipeline.offline.running:
	case err := <-done:
		cancel()
		t.Fatalf("Start returned before the pipeline was running: %v", err)
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("pipeline did not start")
	}
	t.Cleanup(func() { cancel(); <-done })
}

func (pipeline *sdkPipeline) deliver(t *testing.T, spec roleEvent) {
	t.Helper()
	response := pipeline.dispatcher.Handle(t.Context(), &larkevent.EventReq{Body: spec.body()})
	if response == nil || response.StatusCode != http.StatusOK {
		t.Fatalf("official dispatcher rejected the fixture event: %#v", response)
	}
}

func (pipeline *sdkPipeline) next(t *testing.T) imgateway.InboundEvent {
	t.Helper()
	select {
	case event := <-pipeline.inbound:
		return event
	case <-time.After(3 * time.Second):
		t.Fatal("no inbound event reached the application")
		return imgateway.InboundEvent{}
	}
}

func (pipeline *sdkPipeline) expectNone(t *testing.T) {
	t.Helper()
	select {
	case event := <-pipeline.inbound:
		t.Fatalf("unexpected inbound event: %#v", event)
	case <-time.After(300 * time.Millisecond):
	}
}

const matchingBotInfo = `{"code":0,"msg":"success","bot":{"open_id":"` + roleBotOpen + `","app_name":"Role Bot","activate_status":2}}`

func TestRoleAdapterThroughOfficialSDKPipelineFiltersBeforeApplication(t *testing.T) {
	pipeline := newSDKPipeline(t, matchingBotInfo)
	pipeline.start(t)
	if pipeline.http.infoCalls.Load() != 1 {
		t.Fatalf("the Bot identity must come from a real bot/v3/info read: calls=%d", pipeline.http.infoCalls.Load())
	}
	// 依次投递：其他 App、Bot 发送者、自身回声、未知类型，最后才是真人。同一聊天由
	// 官方管线串行处理，所以先到达应用的只能是真人消息，且 hook 只执行一次。
	for index, mutate := range []func(*roleEvent){
		func(e *roleEvent) { e.appID = "cli_other_app" },
		func(e *roleEvent) { e.senderType = "bot" },
		func(e *roleEvent) { e.openID = roleBotOpen },
		func(e *roleEvent) { e.senderType = "" },
	} {
		spec := humanEvent(fmt.Sprintf("noise-%d", index))
		mutate(&spec)
		pipeline.deliver(t, spec)
	}
	pipeline.deliver(t, humanEvent("real"))
	event := pipeline.next(t)
	if event.ExternalMessageID != "om_real" || event.RoleIngress() != testRoleIngress() || event.SenderKind != imgateway.SenderKindUser || event.SenderUnionID != "on_alice" {
		t.Fatalf("event=%#v", event)
	}
	if pipeline.hooks.Load() != 1 {
		t.Fatalf("hook ran for %d events; filtered events must never reach it", pipeline.hooks.Load())
	}
	pipeline.expectNone(t)
}

func TestRoleAdapterThroughOfficialSDKPipelineTreatsGroupMentionsFromFrozenIdentity(t *testing.T) {
	pipeline := newSDKPipeline(t, matchingBotInfo)
	pipeline.start(t)
	spec := humanEvent("group")
	spec.chatType, spec.content = "group", "@_user_1 帮忙看下"
	spec.mentions = fmt.Sprintf(`[{"key":"@_user_1","id":{"union_id":"","user_id":"","open_id":%q},"name":"Role Bot","tenant_key":%q}]`, roleBotOpen, roleScope)
	pipeline.deliver(t, spec)
	event := pipeline.next(t)
	if !event.MentionedBot || event.Text != "帮忙看下" || event.ChatType != imgateway.ChatTypeGroup || event.RoleIngress() != testRoleIngress() {
		t.Fatalf("event=%#v", event)
	}
}

func TestRoleAdapterThroughOfficialSDKPipelineNeverGoesOnlineWithBadBotIdentity(t *testing.T) {
	for name, botInfo := range map[string]string{
		"provider error":       `{"code":99991672,"msg":"no permission"}`,
		"empty open id":        `{"code":0,"msg":"success","bot":{"open_id":"","app_name":"Role Bot","activate_status":2}}`,
		"different bot":        `{"code":0,"msg":"success","bot":{"open_id":"ou_other_bot","app_name":"Role Bot","activate_status":2}}`,
		"malformed body":       `not json`,
		"missing bot document": `{"code":0,"msg":"success"}`,
	} {
		t.Run(name, func(t *testing.T) {
			pipeline := newSDKPipeline(t, botInfo)
			if err := pipeline.adapter.Start(t.Context()); !errors.Is(err, imgateway.ErrIdentityUnverified) {
				t.Fatalf("Start err=%v", err)
			}
			// 官方 Channel 读取身份失败时不会做回声过滤，事件会直接送到适配器；适配器自己的门必须拦住。
			pipeline.deliver(t, humanEvent("blocked"))
			pipeline.expectNone(t)
			if pipeline.hooks.Load() != 0 {
				t.Fatal("hook ran on an unverified role connection")
			}
		})
	}
}

// --- 一次性生命周期：Start 返回、Stop、并发 ---

func assertRoleClosed(t *testing.T, adapter *SDKAdapter, handler func(context.Context, *channeltypes.NormalizedMessage) error) {
	t.Helper()
	if adapter.connectedReportAllowed() {
		t.Error("a finished/stopped/failed role adapter still reports connected")
	}
	if err := adapter.SendBotReply(t.Context(), roleReply("closed")); !errors.Is(err, imgateway.ErrIdentityUnverified) {
		t.Errorf("closed gate allowed an outbound reply: %v", err)
	}
	if err := handler(t.Context(), humanEvent("closed").normalized(t)); !errors.Is(err, imgateway.ErrIdentityUnverified) {
		t.Errorf("closed gate accepted inbound: %v", err)
	}
}

// endedTransport 的 Start 立即结束，代表“连接已经结束”的官方 Start 返回；用它验证
// 正常返回 nil 与错误返回都会关门，而不是让阻塞 fake 在同步调用里等待。
type endedTransport struct {
	*roleTransport
	err error
}

func (transport endedTransport) Start(context.Context) error {
	transport.starts.Add(1)
	return transport.err
}

func TestRoleAdapterCloseGateWhenTransportStartReturns(t *testing.T) {
	for name, startErr := range map[string]error{"nil": nil, "error": errors.New("websocket failed")} {
		t.Run(name, func(t *testing.T) {
			harness := newRoleHarness(t, matchingBot())
			harness.adapter.transport = endedTransport{roleTransport: harness.transport, err: startErr}
			harness.adapter.botReplies, harness.adapter.platformCards = &replyDeliveryStoreStub{}, &platformCardKitStub{}
			if err := harness.adapter.Start(t.Context()); !errors.Is(err, startErr) && (startErr != nil || err != nil) {
				t.Fatalf("Start err=%v want %v", err, startErr)
			}
			assertRoleClosed(t, harness.adapter, harness.transport.handler)
			if err := harness.adapter.Start(t.Context()); !errors.Is(err, imgateway.ErrForbidden) || harness.transport.starts.Load() != 1 {
				t.Fatalf("a finished adapter must not restart: err=%v starts=%d", err, harness.transport.starts.Load())
			}
		})
	}
}

func TestRoleAdapterRunContextEndClosesGate(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.adapter.botReplies, harness.adapter.platformCards = &replyDeliveryStoreStub{}, &platformCardKitStub{}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- harness.adapter.Start(ctx) }()
	<-harness.transport.running
	if !harness.adapter.connectedReportAllowed() {
		t.Fatal("a running verified connection must be open")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Start err=%v", err)
	}
	assertRoleClosed(t, harness.adapter, harness.transport.handler)
}

func TestRoleAdapterStopDuringIdentityReadCannotReopen(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.transport.readEntered, harness.transport.readRelease = make(chan struct{}), make(chan struct{})
	harness.adapter.botReplies, harness.adapter.platformCards = &replyDeliveryStoreStub{}, &platformCardKitStub{}
	done := make(chan error, 1)
	go func() { done <- harness.adapter.Start(t.Context()) }()
	<-harness.transport.readEntered
	if err := harness.adapter.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	close(harness.transport.readRelease)
	if err := <-done; !errors.Is(err, imgateway.ErrIdentityUnverified) || harness.transport.starts.Load() != 0 {
		t.Fatalf("Start err=%v starts=%d", err, harness.transport.starts.Load())
	}
	assertRoleClosed(t, harness.adapter, harness.transport.handler)
}

func TestRoleAdapterStartCannotRacePastStop(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.transport.stopEntered, harness.transport.stopRelease = make(chan struct{}), make(chan struct{})
	stopped := make(chan error, 1)
	go func() { stopped <- harness.adapter.Stop(t.Context()) }()
	<-harness.transport.stopEntered // Stop 正阻塞在传输层，且不持有适配器锁
	startErr := harness.adapter.Start(t.Context())
	close(harness.transport.stopRelease)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(startErr, imgateway.ErrForbidden) || harness.transport.starts.Load() != 0 || harness.transport.reads.Load() != 0 {
		t.Fatalf("Start slipped past an in-progress Stop: err=%v starts=%d reads=%d", startErr, harness.transport.starts.Load(), harness.transport.reads.Load())
	}
	assertRoleClosed(t, harness.adapter, harness.transport.handler)
}

func TestRoleAdapterSecondStartWhileRunningIsRefused(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	harness.start(t)
	reads := harness.transport.reads.Load()
	if err := harness.adapter.Start(t.Context()); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatalf("second Start err=%v", err)
	}
	if harness.transport.reads.Load() != reads || harness.transport.starts.Load() != 1 || !harness.adapter.connectedReportAllowed() {
		t.Fatal("a refused second Start disturbed the running connection")
	}
}

func TestRoleAdapterStopBeforeStartClosesPermanently(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	if err := harness.adapter.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := harness.adapter.Start(t.Context()); !errors.Is(err, imgateway.ErrForbidden) || harness.transport.starts.Load() != 0 {
		t.Fatalf("Start after Stop err=%v", err)
	}
}

// 官方 Close 可在生命周期回调里调用：适配器不能在持锁时调用 transport.Start/Stop，
// 否则回调重入 Stop 会自锁。fake 的 Start 在运行期内重入 Stop 并检查门状态。
func TestRoleAdapterStopFromTransportCallbackDoesNotDeadlock(t *testing.T) {
	harness := newRoleHarness(t, matchingBot())
	reentrant := &reentrantTransport{roleTransport: harness.transport, adapter: harness.adapter}
	harness.adapter.transport = reentrant
	done := make(chan error, 1)
	go func() { done <- harness.adapter.Start(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start err=%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("re-entering the adapter from the transport callback deadlocked")
	}
	if !reentrant.sawOpen || harness.adapter.connectedReportAllowed() {
		t.Fatalf("sawOpen=%v; the gate must be open during the run and closed after Stop", reentrant.sawOpen)
	}
}

type reentrantTransport struct {
	*roleTransport
	adapter *SDKAdapter
	sawOpen bool
}

func (transport *reentrantTransport) Start(ctx context.Context) error {
	transport.sawOpen = transport.adapter.connectedReportAllowed()
	return transport.adapter.Stop(ctx)
}
