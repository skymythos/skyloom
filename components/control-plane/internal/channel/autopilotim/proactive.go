package autopilotim

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (s *Supervisor) SetGroupCollaborationHooks(hooks GroupCollaborationHooks) error {
	if s == nil || s.bridge == nil {
		return autopilot.ErrUnavailable
	}
	s.bridge.setHooks(hooks)
	return nil
}

func (s *Supervisor) HasTrackedCard(connectionID, replyID string) bool {
	if s == nil || s.bridge == nil || s.bridge.cards == nil {
		return false
	}
	rec := s.bridge.cards.getByReplyOrMessage(strings.TrimSpace(connectionID), strings.TrimSpace(replyID), "")
	return rec != nil && rec.hasExternalMessage()
}

func (s *Supervisor) SendProactiveReply(ctx context.Context, connectionID string, reply imgateway.Reply) (string, error) {
	conn, err := s.loadActiveConnection(ctx, connectionID)
	if err != nil {
		return "", err
	}
	prepared := decorateProactiveReply(conn, reply)
	proactiveRec := s.stageProactiveCardRecord(conn, prepared)
	proactiveRec.sendMu.Lock()
	defer proactiveRec.sendMu.Unlock()
	proactiveRec.mu.Lock()
	if len(prepared.Delivery) == 0 && len(proactiveRec.Delivery) > 0 {
		prepared.Delivery = append(json.RawMessage(nil), proactiveRec.Delivery...)
	}
	if prepared.ExternalMessageID == "" && proactiveRec.ExternalMessageID != "" {
		prepared.ExternalMessageID = proactiveRec.ExternalMessageID
	}
	proactiveRec.mu.Unlock()
	var capturedMsgID string
	captureStore := proactiveDeliveryCapture{
		inner: s.bridge.deliveryStore(),
		onSave: func(r imgateway.Reply) {
			if id := strings.TrimSpace(r.ExternalMessageID); id != "" {
				capturedMsgID = id
			}
		},
	}
	if err := s.deliverProactiveReply(ctx, conn, prepared, captureStore); err != nil {
		return "", err
	}
	if capturedMsgID != "" {
		return capturedMsgID, nil
	}
	return proactiveRec.externalMessageID(), nil
}

// SendProactiveMedia 主动向已激活的 IM 连接发送图片或文件附件。
func (s *Supervisor) SendProactiveMedia(ctx context.Context, connectionID string, reply imgateway.Reply, media imgateway.OutboundMedia) error {
	conn, err := s.loadActiveConnection(ctx, connectionID)
	if err != nil {
		return err
	}
	prepared := decorateProactiveReply(conn, reply)
	s.mu.Lock()
	w := s.workers[conn.ID]
	s.mu.Unlock()
	if w != nil && w.adapter != nil {
		ms, ok := w.adapter.(imgateway.MediaSender)
		if !ok {
			return autopilot.ErrUnavailable
		}
		return ms.SendBotMedia(ctx, prepared, media)
	}
	creds, err := s.service.DecryptIMCredentials(ctx, conn)
	if err != nil {
		return err
	}
	cfg := buildAdapterConfig(conn, creds, s.bridge.deliveryStore(), nil, func(context.Context, imgateway.InboundEvent) error { return nil }, nil, nil, nil, nil)
	adapter, err := s.registry.Open(cfg)
	if err != nil {
		return err
	}
	ms, ok := adapter.(imgateway.MediaSender)
	if !ok {
		return autopilot.ErrUnavailable
	}
	if verifier, ok := adapter.(imgateway.OneShotVerifier); ok {
		if err := verifier.VerifyReady(ctx); err != nil {
			return err
		}
	}
	return ms.SendBotMedia(ctx, prepared, media)
}

func (s *Supervisor) loadActiveConnection(ctx context.Context, connectionID string) (autopilot.IMConnection, error) {
	if s == nil || s.service == nil || s.service.Store == nil {
		return autopilot.IMConnection{}, autopilot.ErrUnavailable
	}
	conn, err := s.service.Store.GetIMConnection(ctx, strings.TrimSpace(connectionID))
	if err != nil {
		return autopilot.IMConnection{}, err
	}
	if !conn.Enabled || conn.RevokedAt != nil {
		return autopilot.IMConnection{}, autopilot.ErrUnavailable
	}
	return conn, nil
}

func decorateProactiveReply(conn autopilot.IMConnection, reply imgateway.Reply) imgateway.Reply {
	reply.Provider = conn.Provider
	reply.TenantID = conn.ExternalScope
	reply.ConnectionID = conn.ID
	reply.ManagedAgentID = conn.AgentID
	reply.ExternalScope = conn.ExternalScope
	reply.ExternalBotID = conn.ExternalBotID
	reply.BindingGeneration = 1
	if reply.ID == "" {
		reply.ID = newRuntimeToken("proactive")
	}
	return reply
}

func (s *Supervisor) stageProactiveCardRecord(conn autopilot.IMConnection, reply imgateway.Reply) *cardRecord {
	if existing := s.bridge.cards.getByReplyOrMessage(conn.ID, reply.ID, ""); existing != nil {
		return existing
	}
	rec := &cardRecord{
		ReplyID:       reply.ID,
		ConnectionID:  conn.ID,
		Provider:      conn.Provider,
		ExternalScope: conn.ExternalScope,
		ExternalBotID: conn.ExternalBotID,
		WorkspaceID:   conn.WorkspaceID,
		AgentID:       conn.AgentID,
		ChatID:        reply.ChatID,
		ChatType:      reply.ChatType,
		Active:        false,
		UpdatedAt:     s.now(),
	}
	s.bridge.cards.put(rec)
	return rec
}

func (s *Supervisor) deliverProactiveReply(ctx context.Context, conn autopilot.IMConnection, reply imgateway.Reply, store imgateway.ReplyDeliveryStore) error {
	s.mu.Lock()
	w := s.workers[conn.ID]
	s.mu.Unlock()
	if w != nil && w.adapter != nil {
		return w.adapter.SendBotReply(ctx, reply)
	}
	creds, err := s.service.DecryptIMCredentials(ctx, conn)
	if err != nil {
		return err
	}
	cfg := buildAdapterConfig(conn, creds, store, nil, func(context.Context, imgateway.InboundEvent) error { return nil }, nil, nil, nil, nil)
	adapter, err := s.registry.Open(cfg)
	if err != nil {
		return err
	}
	if verifier, ok := adapter.(imgateway.OneShotVerifier); ok {
		if err := verifier.VerifyReady(ctx); err != nil {
			return err
		}
	}
	return adapter.SendBotReply(ctx, reply)
}

type proactiveDeliveryCapture struct {
	inner  imgateway.ReplyDeliveryStore
	onSave func(imgateway.Reply)
}

func (p proactiveDeliveryCapture) SaveReplyDelivery(ctx context.Context, reply imgateway.Reply, raw json.RawMessage) error {
	if p.onSave != nil {
		p.onSave(reply)
	}
	if p.inner != nil {
		return p.inner.SaveReplyDelivery(ctx, reply, raw)
	}
	return nil
}

func buildAdapterConfig(
	conn autopilot.IMConnection,
	creds map[string]string,
	botReplies imgateway.ReplyDeliveryStore,
	roleActions imgateway.RoleCardActionHandler,
	onInbound func(context.Context, imgateway.InboundEvent) error,
	onState func(string, error),
	inboundHook func(context.Context, imgateway.InboundEvent) (imgateway.InboundEvent, bool, error),
	groupLifecycle func(context.Context, imgateway.GroupLifecycleEvent) error,
	messageLifecycle func(context.Context, imgateway.MessageLifecycleEvent) error,
) imgateway.AdapterConfig {
	if botReplies == nil {
		botReplies = noopReplyDeliveryStore{}
	}
	cfg := imgateway.AdapterConfig{
		Provider:          conn.Provider,
		TenantID:          conn.ExternalScope,
		RoleIngress:       expectedRoleIngress(conn),
		RoleActions:       roleActions,
		InboundHook:       inboundHook,
		HandleInbound:     onInbound,
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return imgateway.ErrForbidden },
		BotReplies:        botReplies,
		GroupLifecycle:    groupLifecycle,
		MessageLifecycle:  messageLifecycle,
		OnState:           onState,
	}
	applyProviderCredentials(&cfg, conn.Provider, creds)
	return cfg
}

func applyProviderCredentials(cfg *imgateway.AdapterConfig, provider string, creds map[string]string) {
	switch provider {
	case "feishu":
		cfg.AppID = creds["appId"]
		cfg.AppSecret = creds["appSecret"]
		cfg.Domain = feishuOpenOrigin
	case "lark":
		cfg.AppID = creds["appId"]
		cfg.AppSecret = creds["appSecret"]
		cfg.Domain = larkOpenOrigin
	case "slack":
		cfg.AppID = creds["appId"]
		cfg.BotToken = creds["botToken"]
		cfg.SigningSecret = creds["signingSecret"]
		cfg.AppToken = creds["appToken"]
	case "wecom":
		cfg.BotID = creds["botId"]
		cfg.BotSecret = creds["secret"]
	case "dingtalk":
		cfg.AppID = creds["appKey"]
		cfg.AppSecret = creds["appSecret"]
		cfg.RobotCode = creds["robotCode"]
	}
}
