package chatbridge

import (
	"context"
	"encoding/json"
	"fmt"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	channelinteraction "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/interaction"
	core "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"sync"
)

// larkInteractionBridge 持有当前真实插件会话；无连接时不确认送达，配置换代移除旧sender。
// 初期只允许明确个人绑定；群受众摘要合同未实现前不能把个人事项投向群。
type LarkInteractionBridge struct {
	Messages *channelinteraction.MessageStore
	Items    *core.ItemService
	mu       sync.RWMutex
	sessions map[string]*LarkInteractionSession
}
type LarkInteractionSession struct {
	provider, tenant string
	connected        bool
	application      *conversation.Application
	sender           channelinteraction.ExternalSender
	ctx              context.Context
}

func (s *LarkInteractionSession) bindCancel(cancel context.CancelFunc) func() bool {
	return context.AfterFunc(s.ctx, cancel)
}

func (b *LarkInteractionBridge) ReplaySafe() bool { return false }
func (b *LarkInteractionBridge) SendNotification(ctx context.Context, d core.NotificationDelivery) (json.RawMessage, error) {
	b.mu.RLock()
	s := b.sessions[d.Target.Provider+"\x00"+d.Target.TenantID]
	if s == nil || !s.connected || s.ctx == nil || s.ctx.Err() != nil {
		b.mu.RUnlock()
		return nil, core.ErrDeliveryNotSent
	}
	sender := s.sender
	b.mu.RUnlock()
	deliveryCtx, cancel := context.WithCancel(ctx)
	stop := s.bindCancel(cancel)
	defer stop()
	defer cancel()
	if _, err := authorizeInteractionActor(deliveryCtx, s.application, imgateway.CardActionEvent{Provider: d.Target.Provider, TenantID: d.Target.TenantID, ExternalChatID: d.Target.ChatID, SenderExternalID: d.Target.ExternalActorID}, d.Target, d.Event.WorkspaceID); err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrDeliveryNotSent, err)
	}
	return sender.SendNotification(deliveryCtx, d)
}
func authorizeInteractionActor(ctx context.Context, app *conversation.Application, event imgateway.CardActionEvent, target core.DeliveryTarget, workspace string) (string, error) {
	if target.DestinationKind != "direct_message" || target.ExternalActorID == "" || event.SenderExternalID != target.ExternalActorID {
		return "", imgateway.ErrForbidden
	}
	actor, err := app.AuthorizeActor(ctx, conversation.InboundEvent{Provider: event.Provider, TenantID: event.TenantID, ExternalChatID: event.ExternalChatID, SenderExternalID: event.SenderExternalID})
	if err != nil {
		return "", err
	}
	if actor.Binding.IsGroup() || actor.Binding.WorkspaceID != workspace || actor.Binding.Revision != target.BindingRevision || actor.UserID != target.UserID {
		return "", imgateway.ErrForbidden
	}
	return actor.UserID, nil
}
func (b *LarkInteractionBridge) Configure(config *imgateway.AdapterConfig, app *conversation.Application, cards *conversation.CardActions, repository conversation.Repository) (*LarkInteractionSession, error) {
	if b.Messages == nil || b.Items == nil || cards == nil || config.BotReplies == nil {
		return nil, core.ErrUnavailable
	}
	inbox, ok := repository.(conversation.CardActionStore)
	if !ok {
		return nil, core.ErrUnavailable
	}
	actions, err := channelinteraction.NewActions(b.Messages, b.Items, func(ctx context.Context, event imgateway.CardActionEvent, target core.DeliveryTarget, workspace string) (string, error) {
		return authorizeInteractionActor(ctx, app, event, target, workspace)
	}, inbox)
	if err != nil {
		return nil, err
	}
	cards.SetInteractionActions(actions)
	config.BotReplies = channelinteraction.ReplyDeliveryRouter{Interactions: b.Messages, Fallback: config.BotReplies}
	session := &LarkInteractionSession{provider: config.Provider, tenant: config.TenantID, application: app}
	report := config.OnState
	config.OnState = func(state string, err error) {
		b.mu.Lock()
		session.connected = state == imgateway.StateConnected
		b.mu.Unlock()
		if report != nil {
			report(state, err)
		}
	}
	return session, nil
}
func (b *LarkInteractionBridge) Attach(ctx context.Context, s *LarkInteractionSession, sender imgateway.ReplySender) func() {
	b.mu.Lock()
	if b.sessions == nil {
		b.sessions = map[string]*LarkInteractionSession{}
	}
	s.ctx = ctx
	s.sender = channelinteraction.ExternalSender{Store: b.Messages, Items: b.Items, Sender: sender}
	key := s.provider + "\x00" + s.tenant
	b.sessions[key] = s
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		if b.sessions[key] == s {
			delete(b.sessions, key)
		}
		s.connected = false
		b.mu.Unlock()
	}
}

func (b *LarkInteractionBridge) ReconcileNotification(ctx context.Context, d core.NotificationDelivery) (json.RawMessage, bool, error) {
	return (channelinteraction.ExternalSender{Store: b.Messages}).ReconcileNotification(ctx, d)
}

// WithIMTurnContext 在服务端可信上下文中标记当前请求来自 IM 渠道，并附加解析到的机器人展示名。
func WithIMTurnContext(ctx context.Context, resolveBotName func(context.Context) string) context.Context {
	ctx = workspaceagent.WithIMChannelTurn(ctx)
	if resolveBotName != nil {
		ctx = workspaceagent.WithChannelBotDisplayName(ctx, resolveBotName(ctx))
	}
	return ctx
}
