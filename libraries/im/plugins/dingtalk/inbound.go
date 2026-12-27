package dingtalk

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type botMessage struct {
	ConversationType  string          `json:"conversationType"`
	ConversationID    string          `json:"conversationId"`
	ConversationTitle string          `json:"conversationTitle"`
	MessageID         string          `json:"msgId"`
	SenderStaffID     string          `json:"senderStaffId"`
	SenderID          string          `json:"senderId"`
	SenderCorpID      string          `json:"senderCorpId"`
	ChatbotCorpID     string          `json:"chatbotCorpId"`
	ChatbotUserID     string          `json:"chatbotUserId"`
	RobotCode         string          `json:"robotCode"`
	IsInAtList        bool            `json:"isInAtList"`
	MessageType       string          `json:"msgtype"`
	Content           json.RawMessage `json:"content,omitempty"`
	Text              struct {
		Content string `json:"content"`
	} `json:"text"`
}

// handleCallback 仅在专属 Stream 收到匹配 robotCode 的回调后开放投递，
// 首条可信消息也须经过正常受理；缺少企业 userid 或 Bot 回声不能触发执行。
func (a *Adapter) handleCallback(ctx context.Context, message streamMessage) error {
	var in botMessage
	if json.Unmarshal([]byte(message.Data), &in) != nil || in.RobotCode != a.cfg.RobotCode {
		return imgateway.ErrForbidden
	}
	a.mu.Lock()
	connected := !a.closed && !a.ready
	if connected {
		a.ready = true
	}
	ready := a.ready && !a.closed
	a.mu.Unlock()
	if !ready {
		return imgateway.ErrIdentityUnverified
	}
	if connected && a.cfg.OnState != nil {
		a.cfg.OnState(imgateway.StateConnected, nil)
	}
	event, err := a.normalize(in)
	if err != nil {
		return err
	}
	return a.routeInbound(ctx, event)
}

func (a *Adapter) normalize(m botMessage) (imgateway.InboundEvent, error) {
	if m.MessageID == "" || m.SenderStaffID == "" || m.SenderID == "" || m.ChatbotUserID == "" || m.SenderID == m.ChatbotUserID {
		return imgateway.InboundEvent{}, imgateway.ErrForbidden
	}
	if a.cfg.RoleIngress.IsZero() && !matchesDingTalkCorp(a.cfg.TenantID, m.SenderCorpID, m.ChatbotCorpID) {
		return imgateway.InboundEvent{}, imgateway.ErrForbidden
	}
	chatType, chatID := imgateway.ChatTypeDirect, m.SenderStaffID
	switch m.ConversationType {
	case "1":
	case "2":
		chatType, chatID = imgateway.ChatTypeGroup, m.ConversationID
	default:
		return imgateway.InboundEvent{}, imgateway.ErrInvalid
	}
	rawText, text, mediaRefs, unsupported := m.messageContent(chatType)
	attachments := a.registerInboundMedia(m.MessageID, mediaRefs)
	// Content 可能包含临时媒体下载凭据。只保留归一化后的文本作为入站证据。
	m.Content = nil
	m.Text.Content = rawText
	payload, _ := json.Marshal(m)
	role := a.cfg.RoleIngress
	event := imgateway.InboundEvent{Provider: "dingtalk", TenantID: a.cfg.TenantID, ExternalChatID: chatID, ExternalChatName: strings.TrimSpace(m.ConversationTitle), EventID: m.MessageID, ExternalMessageID: m.MessageID, ExternalThreadID: m.MessageID, SenderExternalID: m.SenderStaffID, SenderUserID: m.SenderStaffID, SenderTenantKey: strings.TrimSpace(m.SenderCorpID), ReceiverTenantKey: strings.TrimSpace(m.ChatbotCorpID), SenderKind: imgateway.SenderKindUser, ChatType: chatType, GroupCoverage: imgateway.CoverageMentionsOnly, Text: text, RawText: rawText, MentionedBot: m.IsInAtList, Attachments: attachments, UnsupportedContent: unsupported, Payload: payload, OccurredAt: time.Now().UTC(), ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ReceiverExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
	if !event.Valid() {
		return imgateway.InboundEvent{}, imgateway.ErrInvalid
	}
	return event, nil
}

func (a *Adapter) routeInbound(ctx context.Context, event imgateway.InboundEvent) error {
	if action, handled := setupCommand(event); handled {
		if a.cfg.RoleSetup == nil || !action.Valid() {
			return imgateway.ErrInvalid
		}
		return a.cfg.RoleSetup.HandleRoleSetup(ctx, action)
	}
	if a.cfg.InboundHook != nil {
		original := event
		var handled bool
		var err error
		event, handled, err = a.cfg.InboundHook(ctx, event)
		if err != nil {
			return err
		}
		if handled {
			return nil
		}
		if !sameInboundRoute(original, event) {
			return imgateway.ErrForbidden
		}
	}
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	return a.cfg.HandleInbound(ctx, event)
}

func sameInboundRoute(original, event imgateway.InboundEvent) bool {
	return event.Valid() && event.RoleIngress() == original.RoleIngress() && event.ExternalChatID == original.ExternalChatID && event.SenderExternalID == original.SenderExternalID && event.ChatType == original.ChatType && event.EventID == original.EventID
}

func setupCommand(event imgateway.InboundEvent) (imgateway.RoleSetupAction, bool) {
	if len(event.Attachments) > 0 {
		return imgateway.RoleSetupAction{}, false
	}
	if event.ChatType == imgateway.ChatTypeGroup && event.MentionedBot {
		text := strings.TrimSpace(event.Text)
		if pos := strings.Index(text, "/sky-setup"); pos > 0 && strings.HasPrefix(text, "@") && !strings.ContainsAny(text[:pos], "\r\n") {
			event.Text = text[pos:]
		}
	}
	return imgateway.ParseRoleSetupText(event)
}
