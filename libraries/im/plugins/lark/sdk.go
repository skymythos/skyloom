package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/channel"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

const (
	feishuDomain = "https://open.feishu.cn"
	larkDomain   = "https://open.larksuite.com"
)

// ChannelTransport is the narrow official-SDK seam used by the adapter. It is
// intentionally testable without opening a real websocket.
type ChannelTransport interface {
	OnMessage(func(context.Context, *channeltypes.NormalizedMessage) error)
	Send(context.Context, *channeltypes.SendInput) (*channeltypes.SendResult, error)
	Start(context.Context) error
	Stop(context.Context) error
}

type SDKConfig = imgateway.AdapterConfig

// CardPatcher updates an already delivered interactive card in place. It is a
// separate seam from ChannelTransport because the official Channel only sends
// new messages; patching goes through im.v1.message.patch on the raw client.
//
// Required Lark app scope: "更新应用发送的消息卡片" (im.v1.message.patch). Without
// it every patch fails and the card freezes at its first state.
type CardPatcher interface {
	PatchCard(ctx context.Context, messageID, card string) error
}

// CardCreator uses IM reply's UUID dedupe, which ChannelTransport.Send does
// not expose. A progress card's stable Turn key makes retries converge while
// message_id recording catches all later patches.
type CardCreator interface {
	CreateCard(ctx context.Context, replyMessageID, card, uuid string) (string, error)
}

// SDKAdapter owns only Lark transport translation. Application owns all
// authorization, idempotency, session binding and durable work.
type SDKAdapter struct {
	config    SDKConfig
	transport ChannelTransport

	// cards and patcher are set when progress cards are enabled. Without them
	// a progress row is refused instead of being posted as a second message.
	cards             imgateway.ProgressCardStore
	patcher           CardPatcher
	creator           CardCreator
	actions           imgateway.CardActionHandler
	longAnswers       longAnswerSender
	mainCards         chatCardCreator
	botReplies        imgateway.ReplyDeliveryStore
	platformCards     platformCardKit
	flow              flowPoster
	resolveUnionByOID func(context.Context, string) string
	unionCache        operatorUnionCache
	resolveChatName   func(context.Context, string) string
	chatNameCache     operatorUnionCache

	// role 只在角色模式下使用，保存当前运行及其身份门；零值（旧的平台助手
	// 路径）不使用它。
	role roleLifecycle
}

func NewOfficialSDKAdapter(config SDKConfig) (*SDKAdapter, error) {
	config.Provider = strings.TrimSpace(config.Provider)
	config.TenantID = strings.TrimSpace(config.TenantID)
	config.AppID = strings.TrimSpace(config.AppID)
	config.AppSecret = strings.TrimSpace(config.AppSecret)
	config.Domain = strings.TrimRight(strings.TrimSpace(config.Domain), "/")
	if config.Provider == "" || config.TenantID == "" || config.AppID == "" || config.AppSecret == "" || config.HandleInbound == nil || config.AuthorizeDelivery == nil {
		return nil, imgateway.ErrInvalid
	}
	if config.Domain == "" {
		config.Domain = feishuDomain
		if config.Provider == "lark" {
			config.Domain = larkDomain
		}
	}
	client := lark.NewClient(config.AppID, config.AppSecret, lark.WithOpenBaseUrl(config.Domain))
	// The Channel registers its im.message.receive_v1 handler on the websocket
	// client's event dispatcher; without one the client silently drops every
	// event, so the dispatcher must be created here. Verification token and
	// encrypt key are empty because long-connection events are not signed.
	eventDispatcher := dispatcher.NewEventDispatcher("", "")
	wsClient := larkws.NewClient(config.AppID, config.AppSecret, larkws.WithDomain(config.Domain), larkws.WithEventHandler(eventDispatcher))
	transport := newSDKChannel(client, wsClient)
	adapter, err := newSDKAdapter(config, transport)
	if err != nil {
		return nil, err
	}
	adapter.flow = larkFlowPoster{client: client}
	// Channel.Start replaces the raw websocket callbacks with its own
	// dispatchers, so lifecycle hooks must be registered on the Channel; hooks
	// set directly on wsClient are silently overwritten. The SDK fires ready
	// even when the Bot identity could not be read, so a role connection is
	// only reported connected while its identity is verified.
	if config.OnState != nil {
		report := config.OnState
		connected := func() {
			if adapter.connectedReportAllowed() {
				report(imgateway.StateConnected, nil)
				return
			}
			report(imgateway.StateConnectionFailed, imgateway.ErrIdentityUnverified)
		}
		transport.OnReady(connected)
		transport.OnReconnected(connected)
		transport.OnReconnecting(func() { report(imgateway.StateReconnecting, nil) })
		transport.OnDisconnected(func() { report(imgateway.StateDisconnected, nil) })
		transport.OnError(func(err error) { report(imgateway.StateConnectionFailed, err) })
	}
	adapter.patcher = larkCardPatcher{client: client}
	adapter.creator = larkCardCreator{client: client}
	adapter.mainCards = larkChatCardCreator{client: client}
	adapter.platformCards = larkPlatformCardKit{client: client}
	adapter.botReplies = config.BotReplies
	adapter.longAnswers = larkLongAnswerSender{client: client}
	adapter.resolveUnionByOID = newUnionByOpenIDResolver(client)
	adapter.resolveChatName = newChatNameResolver(client)
	// Channel registers only message callbacks here. Register the Card JSON 2.0
	// action callback directly so its response can provide a safe toast instead
	// of returning application errors through the long connection.
	eventDispatcher.OnP2ChatDisbandedV1(adapter.handleChatDisbanded)
	eventDispatcher.OnP2ChatMemberBotAddedV1(adapter.handleChatBotAdded)
	eventDispatcher.OnP2ChatMemberBotDeletedV1(adapter.handleChatBotRemoved)
	eventDispatcher.OnP2MessageRecalledV1(adapter.handleMessageRecalled)
	eventDispatcher.OnP2CardActionTrigger(func(ctx context.Context, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
		return adapter.handleOfficialCardAction(ctx, event)
	})
	return adapter, nil
}

// newSDKChannel builds the official Channel with the policy the adapter relies
// on. The SDK policy gate drops un-mentioned group messages before any handler
// runs. Application owns mention gating (a bound thread continues without a
// new @), so the gate is opened here and MentionedBot / MentionAll are
// forwarded on the imgateway.InboundEvent instead.
func newSDKChannel(client *lark.Client, wsClient *larkws.Client) channeltypes.Channel {
	deliverAll := true
	policy := channeltypes.PolicyConfig{RequireMention: new(bool), RespondToMentionAll: &deliverAll}
	return channel.NewChannel(client, wsClient, channeltypes.WithPolicyConfig(policy), channeltypes.WithSafetyConfig(sdkSafetyConfig()))
}

// larkCardPatcher is the official-SDK implementation of CardPatcher. It calls
// PATCH /open-apis/im/v1/messages/:message_id with the card body, which is the
// only way to edit a card the app has already sent.
type larkCardPatcher struct{ client *lark.Client }

type larkCardCreator struct{ client *lark.Client }

func (creator larkCardCreator) CreateCard(ctx context.Context, replyMessageID, card, uuid string) (string, error) {
	if creator.client == nil || strings.TrimSpace(replyMessageID) == "" || strings.TrimSpace(card) == "" || strings.TrimSpace(uuid) == "" {
		return "", imgateway.ErrInvalid
	}
	request := larkim.NewReplyMessageReqBuilder().MessageId(replyMessageID).Body(larkim.NewReplyMessageReqBodyBuilder().Content(card).MsgType("interactive").ReplyInThread(true).Uuid(uuid).Build()).Build()
	response, err := creator.client.Im.V1.Message.Reply(ctx, request)
	if err != nil {
		return "", err
	}
	if !response.Success() || response.Data == nil || response.Data.MessageId == nil || strings.TrimSpace(*response.Data.MessageId) == "" {
		return "", fmt.Errorf("create Lark card: code %d", response.Code)
	}
	return *response.Data.MessageId, nil
}

func (patcher larkCardPatcher) PatchCard(ctx context.Context, messageID, card string) error {
	if patcher.client == nil || strings.TrimSpace(messageID) == "" || strings.TrimSpace(card) == "" {
		return imgateway.ErrInvalid
	}
	request := larkim.NewPatchMessageReqBuilder().MessageId(messageID).Body(larkim.NewPatchMessageReqBodyBuilder().Content(card).Build()).Build()
	response, err := patcher.client.Im.V1.Message.Patch(ctx, request)
	if err != nil {
		return err
	}
	if !response.Success() {
		return fmt.Errorf("patch Lark card: code %d", response.Code)
	}
	return nil
}

// sdkSafetyConfig keeps the SDK's dedup cache and stale-message window but
// disables its per-chat batching. The batcher merges consecutive messages of
// one chat (also from different senders) into one NormalizedMessage carrying
// only the last message id, which would break the per-message receipt,
// message binding and reply-to-message contract of Application. MaxMessages
// of 1 flushes on every push and DelayMs of 0 removes the debounce timer.
func sdkSafetyConfig() channeltypes.SafetyConfig {
	safety := channeltypes.DefaultChannelConfig().Safety
	safety.Batch.MaxMessages = 1
	safety.Batch.DelayMs = 0
	return safety
}

func newSDKAdapter(config SDKConfig, transport ChannelTransport) (*SDKAdapter, error) {
	if transport == nil || config.HandleInbound == nil || config.AuthorizeDelivery == nil || strings.TrimSpace(config.Provider) == "" || strings.TrimSpace(config.TenantID) == "" {
		return nil, imgateway.ErrInvalid
	}
	if err := validateRoleConfig(config, transport); err != nil {
		return nil, err
	}
	adapter := &SDKAdapter{config: config, transport: transport, cards: config.Cards, actions: config.Actions, botReplies: config.BotReplies}
	transport.OnMessage(adapter.handleMessage)
	return adapter, nil
}

// Start 在角色模式下只能执行一次（见 startRole）：先读取并核对 Bot 身份，失败时
// 不建立传输层连接；官方传输层 Start 同步阻塞到连接结束，返回（含 nil）即永久
// 关闭该 adapter。旧的平台助手模式直接启动传输层，行为不变。
func (adapter *SDKAdapter) Start(ctx context.Context) error {
	if adapter.roleModeEnabled() {
		return adapter.startRole(ctx)
	}
	return adapter.transport.Start(ctx)
}

// Stop 在角色模式下永久封闭 adapter（终态，见 roleState）：先关闭身份门并取消
// 在途的身份读取/运行，再停止传输层。封闭在调用传输层之前完成，所以 Stop 阻塞期间
// 的 Start、迟到的身份核对、入站和回复都不会重新打开连接；重连使用新的 adapter。
func (adapter *SDKAdapter) Stop(ctx context.Context) error {
	if adapter.roleModeEnabled() {
		adapter.closeRole()
	}
	return adapter.transport.Stop(ctx)
}

func (adapter *SDKAdapter) handleMessage(ctx context.Context, message *channeltypes.NormalizedMessage) error {
	event, admitted, err := adapter.admitMessage(message)
	if err != nil || !admitted {
		return err
	}
	if event.ChatType == imgateway.ChatTypeGroup && event.ExternalChatName == "" {
		event.ExternalChatName = adapter.resolveGroupChatName(ctx, event.ExternalChatID)
	}
	if adapter.config.InboundHook != nil {
		updated, handled, hookErr := adapter.config.InboundHook(ctx, event)
		if hookErr != nil {
			return hookErr
		}
		if handled {
			return nil
		}
		event = updated
	}
	if event.UnsupportedContent && !adapter.roleModeEnabled() {
		// No compatibility text is invented for an attachment. A configured
		// platform hook may have consumed it above; legacy routing keeps rejecting.
		return imgateway.ErrInvalid
	}
	return adapter.config.HandleInbound(ctx, event)
}

// admitMessage 把供应商消息变成可交给 InboundHook 的事件。角色模式走严格入站门，
// 被丢弃的消息返回 admitted=false 且 err=nil；旧模式保持原有的直接规范化。
func (adapter *SDKAdapter) admitMessage(message *channeltypes.NormalizedMessage) (event imgateway.InboundEvent, admitted bool, err error) {
	if adapter.roleModeEnabled() {
		return adapter.admitRoleMessage(message)
	}
	if message != nil {
		if envelope, ok := roleEnvelopeOf(message); ok && envelope.senderKind() != imgateway.SenderKindUser {
			return event, false, nil
		}
	}
	event, err = normalizeSDKMessage(adapter.config.Provider, adapter.config.TenantID, message)
	return event, err == nil, err
}

func normalizeSDKMessage(provider, tenantID string, message *channeltypes.NormalizedMessage) (imgateway.InboundEvent, error) {
	if message == nil {
		return imgateway.InboundEvent{}, imgateway.ErrInvalid
	}
	payload, err := json.Marshal(message)
	if err != nil {
		return imgateway.InboundEvent{}, err
	}
	threadID := message.MessageID
	var rootMessageID, parentMessageID string
	replyInThread := false
	if event, ok := message.RawEvent.(*larkim.P2MessageReceiveV1); ok && event != nil && event.Event != nil && event.Event.Message != nil {
		rootMessageID = strings.TrimSpace(derefString(event.Event.Message.RootId))
		parentMessageID = strings.TrimSpace(derefString(event.Event.Message.ParentId))
		replyInThread = strings.TrimSpace(derefString(event.Event.Message.ThreadId)) != ""
		switch {
		case rootMessageID != "" && (message.ChatType == "p2p" || replyInThread):
			threadID = rootMessageID
			// 群引用回复也有 root_id；只有 thread_id 才证明用户进入了话题。
			// thread_id 是 omt_ 话题标识，reply API 要求 om_ 消息 ID。
			// 话题首条消息没有 root_id 时，以它自身 message_id 建立会话。
		}
	}
	chatType := imgateway.ChatTypeGroup
	if message.ChatType == "p2p" {
		chatType = imgateway.ChatTypeDirect
	}
	mentions := make([]imgateway.Mention, 0, len(message.Mentions))
	text := message.Content
	for _, mention := range message.Mentions {
		value := imgateway.Mention{Key: strings.TrimSpace(mention.Key), ExternalID: strings.TrimSpace(mention.OpenID), Name: strings.TrimSpace(mention.Name), IsBot: mention.IsBot}
		if value.ExternalID == "" {
			value.ExternalID = strings.TrimSpace(mention.UserID)
		}
		mentions = append(mentions, value)
		// Lark text content keeps the placeholder key ("@_user_1") in place
		// of the rendered mention. The bot's own placeholder carries no
		// meaning for the Agent, so it is removed; other mentions stay.
		if chatType == imgateway.ChatTypeGroup && value.IsBot && value.Key != "" {
			text = stripMentionPlaceholder(text, value.Key)
		}
	}
	// A bare "@Bot" leaves the text empty after the placeholder is removed.
	// imgateway.InboundEvent.valid accepts it for mentioned group messages so the
	// Application can answer with an instruction instead of dropping it.
	unsupported := strings.TrimSpace(message.RawContentType) != "" && strings.TrimSpace(message.RawContentType) != "text" && strings.TrimSpace(message.RawContentType) != "post"
	if unsupported {
		text = ""
	}
	event := imgateway.InboundEvent{Provider: strings.TrimSpace(provider), TenantID: strings.TrimSpace(tenantID), ExternalChatID: strings.TrimSpace(message.ChatID), EventID: strings.TrimSpace(message.EventID), ExternalMessageID: strings.TrimSpace(message.MessageID), ExternalThreadID: threadID, RootMessageID: rootMessageID, ParentMessageID: parentMessageID, SenderExternalID: strings.TrimSpace(message.UserID), ChatType: chatType, Text: strings.TrimSpace(text), RawText: message.Content, UnsupportedContent: unsupported, MentionedBot: message.MentionedBot, MentionAll: message.MentionAll, Mentions: mentions, Payload: payload}
	event.ReplyInThread = replyInThread
	event.GroupCoverage = imgateway.CoverageSubscribedMessages
	event.Attachments = normalizedAttachments(provider, tenantID, message)
	// 单次话题指令只在显式 @ 的群文字消息生效；模型、引用及私聊不会修改默认模式。
	if chatType == imgateway.ChatTypeGroup && event.MentionedBot && !unsupported {
		if task, ok := strings.CutPrefix(event.Text, "/topic "); ok && strings.TrimSpace(task) != "" {
			event.Text, event.ReplyInThread = strings.TrimSpace(task), true
		}
	}
	if !event.Valid() {
		return imgateway.InboundEvent{}, imgateway.ErrInvalid
	}
	return event, nil
}

// SendOutbox renders one outbox row. flow.completed posts a chat-level
// message. turn.accepted and turn.rejected answer
// the exact inbound message when its id is present (older rows fall back to
// the thread root); assistant.reply and turn.failed reply to the message when
// one is recorded and otherwise into the thread root.
func (adapter *SDKAdapter) SendOutbox(ctx context.Context, outbox imgateway.Outbox) error {
	// Outbox 载荷只有 provider+tenant 维度，没有连接命名空间；角色连接不能借它
	// 发送，否则同租户的另一个 Bot 会话可能领取并发送。
	if adapter.roleModeEnabled() {
		return imgateway.ErrForbidden
	}
	var payload imgateway.OutboxPayload
	if err := json.Unmarshal(outbox.Payload, &payload); err != nil {
		return err
	}
	// A queued payload is not authority to send. Bind the adapter to exactly one
	// provider tenant and re-check the original actor, chat and frozen thread at
	// delivery time; a stale worker must never publish into another tenant.
	if adapter.config.AuthorizeDelivery == nil || strings.TrimSpace(payload.Provider) != adapter.config.Provider || strings.TrimSpace(payload.TenantID) != adapter.config.TenantID {
		return imgateway.ErrInvalid
	}
	if err := adapter.config.AuthorizeDelivery(ctx, outbox); err != nil {
		return err
	}
	if outbox.Kind == imgateway.OutboxKindFlowCompleted {
		return adapter.postFlow(ctx, payload, strings.TrimSpace(payload.Text))
	}
	threaded, err := adapter.threaded(ctx, payload.Provider, payload.TenantID, payload.ExternalChatID, payload.ExternalThreadID)
	if err != nil {
		return err
	}
	if outbox.Kind == imgateway.OutboxKindProgress {
		if err := adapter.sendProgressCardWithPolicy(ctx, payload, threaded); err != nil {
			return err
		}
		return adapter.sendLongAnswerWithPolicy(ctx, payload, threaded)
	}
	text := strings.TrimSpace(payload.Text)
	replyTo := strings.TrimSpace(payload.ExternalThreadID)
	if id := strings.TrimSpace(payload.ExternalMessageID); id != "" {
		replyTo = id
	}
	if !threaded {
		replyTo = ""
	}
	switch outbox.Kind {
	case imgateway.OutboxKindTurnAccepted:
		text = "已收到，正在处理。"
	case imgateway.OutboxKindAssistantReply, imgateway.OutboxKindTurnFailed, imgateway.OutboxKindTurnRejected:
	default:
		return imgateway.ErrInvalid
	}
	if strings.TrimSpace(payload.ExternalChatID) == "" || text == "" || (threaded && replyTo == "") {
		return imgateway.ErrInvalid
	}
	result, err := adapter.transport.Send(ctx, &channeltypes.SendInput{ChatID: payload.ExternalChatID, ReplyMessageID: replyTo, Markdown: text})
	if err != nil {
		return err
	}
	if result == nil || result.Error != nil {
		if result != nil {
			return result.Error
		}
		return imgateway.ErrInvalid
	}
	return nil
}

// sendProgressCard posts the Turn's card once and patches that same message
// afterwards. The message id is read from the store at delivery time, never
// from the payload: a payload written before an earlier delivery created the
// card would otherwise post a second card into the thread.
//
// The card always replies into the thread root, not the member's message, so
// one thread keeps one visibly updating card.
func (adapter *SDKAdapter) sendProgressCard(ctx context.Context, payload imgateway.OutboxPayload) error {
	threaded, err := adapter.threaded(ctx, payload.Provider, payload.TenantID, payload.ExternalChatID, payload.ExternalThreadID)
	if err != nil {
		return err
	}
	return adapter.sendProgressCardWithPolicy(ctx, payload, threaded)
}

func (adapter *SDKAdapter) sendProgressCardWithPolicy(ctx context.Context, payload imgateway.OutboxPayload, threaded bool) error {
	if payload.Card == nil || strings.TrimSpace(payload.ExternalChatID) == "" || strings.TrimSpace(payload.ExternalThreadID) == "" || adapter.cards == nil {
		return imgateway.ErrInvalid
	}
	key := imgateway.ProgressKey{Provider: payload.Provider, TenantID: payload.TenantID, TurnID: payload.TurnID}
	card, err := RenderProgressCard(*payload.Card)
	if err != nil {
		return err
	}
	messageID, err := adapter.cards.ProgressCardMessageID(ctx, key)
	if err != nil && !errors.Is(err, imgateway.ErrNotFound) {
		return err
	}
	if strings.TrimSpace(messageID) != "" {
		if adapter.patcher == nil {
			return imgateway.ErrInvalid
		}
		return adapter.patcher.PatchCard(ctx, messageID, card)
	}
	messageID, err = adapter.createProgressCard(ctx, payload, card, threaded)
	if err != nil {
		return err
	}
	// Recording the id is what makes the next update a patch. A failure here
	// is retried with the same payload and may post a second card; that is
	// preferred over losing the id and re-posting on every later update.
	return adapter.cards.RecordProgressCardMessageID(ctx, key, messageID, time.Now().UTC())
}

func (adapter *SDKAdapter) createProgressCard(ctx context.Context, payload imgateway.OutboxPayload, card string, policy ...bool) (string, error) {
	threaded := true
	if len(policy) > 0 {
		threaded = policy[0]
	}
	if threaded && adapter.creator != nil {
		return adapter.creator.CreateCard(ctx, payload.ExternalThreadID, card, "progress:"+payload.Provider+":"+payload.TenantID+":"+payload.TurnID)
	}
	if !threaded && adapter.mainCards != nil {
		return adapter.mainCards.CreateCardInChat(ctx, payload.ExternalChatID, card, "progress:"+payload.Provider+":"+payload.TenantID+":"+payload.TurnID)
	}
	replyTo := ""
	if threaded {
		replyTo = payload.ExternalThreadID
	}
	result, err := adapter.transport.Send(ctx, &channeltypes.SendInput{ChatID: payload.ExternalChatID, ReplyMessageID: replyTo, MsgType: "interactive", Card: card})
	if err != nil {
		return "", err
	}
	if result == nil {
		return "", imgateway.ErrInvalid
	}
	if result.Error != nil {
		return "", result.Error
	}
	if strings.TrimSpace(result.MessageID) == "" {
		return "", imgateway.ErrInvalid
	}
	return result.MessageID, nil
}
