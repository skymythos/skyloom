package wecom

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type message struct {
	ID       string `json:"msgid"`
	BotID    string `json:"aibotid"`
	ChatID   string `json:"chatid"`
	ChatType string `json:"chattype"`
	From     struct {
		UserID string `json:"userid"`
	} `json:"from"`
	Type string `json:"msgtype"`
	Text struct {
		Content string `json:"content"`
	} `json:"text"`
	Voice struct {
		Content string `json:"content"`
	} `json:"voice"`
	Compat json.RawMessage `json:"compat_info"`
}

func (a *Adapter) consume(ctx context.Context, events <-chan frame) {
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-events:
			if err := a.handleCallback(ctx, f); err == nil {
				continue
			}
			a.disconnect()
			return
		}
	}
}

func (a *Adapter) disconnect() {
	a.mu.Lock()
	conn := a.conn
	a.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (a *Adapter) handleCallback(ctx context.Context, f frame) error {
	if f.Command == "aibot_event_callback" {
		return a.handleSetupEvent(ctx, f)
	}
	return a.handleMessage(ctx, f)
}

// trustedMessage 只接受官方定义的普通用户消息。compat_info 的任何存在形式都
// 不是可信普通用户；group 回调按官方协议代表用户主动 @ 当前机器人。
func (a *Adapter) trustedMessage(m message) bool {
	return len(m.Compat) == 0 && m.BotID == a.cfg.BotID && m.ID != "" && m.From.UserID != "" && m.From.UserID != a.cfg.BotID
}

func (a *Adapter) handleMessage(ctx context.Context, f frame) error {
	var m message
	if err := json.Unmarshal(f.Body, &m); err != nil {
		return imgateway.ErrInvalid
	}
	if !a.trustedMessage(m) {
		return nil
	}
	kind, chat := imgateway.ChatTypeGroup, m.ChatID
	switch m.ChatType {
	case "single":
		kind, chat = imgateway.ChatTypeDirect, m.From.UserID
	case "group":
	default:
		return nil
	}
	role := a.cfg.RoleIngress
	text, raw, supported := inboundText(m)
	in := imgateway.InboundEvent{Provider: "wecom", TenantID: a.cfg.TenantID, ExternalChatID: chat, EventID: m.ID, ExternalMessageID: m.ID, ExternalThreadID: m.ID, SenderExternalID: m.From.UserID, SenderUserID: m.From.UserID, SenderKind: imgateway.SenderKindUser, ChatType: kind, GroupCoverage: imgateway.CoverageMentionsOnly, Text: text, RawText: raw, MentionedBot: kind == imgateway.ChatTypeGroup, UnsupportedContent: !supported, Payload: f.Body, OccurredAt: time.Now().UTC(), ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ReceiverExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
	if !in.Valid() {
		return nil
	}
	if !a.roleReady() {
		return imgateway.ErrIdentityUnverified
	}
	return a.routeInbound(ctx, in)
}

func (a *Adapter) roleReady() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ready && !a.closed
}

func inboundText(m message) (text, raw string, supported bool) {
	if m.Type == "text" {
		return strings.TrimSpace(m.Text.Content), m.Text.Content, true
	}
	if m.Type == "voice" {
		if text = strings.TrimSpace(m.Voice.Content); text != "" {
			// 角色入口也按前缀识别工作选择和绑定命令。保留转写原文，正文标注来源。
			return "语音转写：\n" + text, m.Voice.Content, true
		}
	}
	return "", "", false
}

func (a *Adapter) routeInbound(ctx context.Context, in imgateway.InboundEvent) error {
	if action, handled := setupCommand(in); handled {
		if a.cfg.RoleSetup == nil || !action.Valid() {
			return imgateway.ErrInvalid
		}
		return a.cfg.RoleSetup.HandleRoleSetup(ctx, action)
	}
	return a.cfg.HandleInbound(ctx, in)
}

// 企业微信的群消息正文包含 @机器人名称，协议没有结构化 mention 坐标。
// 只对 @ 开头且同一行包含命令的群回调裁掉前缀；原事件身份不从文本生成。
func setupCommand(in imgateway.InboundEvent) (imgateway.RoleSetupAction, bool) {
	if in.ChatType == imgateway.ChatTypeGroup {
		text := strings.TrimSpace(in.Text)
		pos := strings.Index(text, "/sky-setup")
		if pos > 0 && strings.HasPrefix(text, "@") && !strings.ContainsAny(text[:pos], "\r\n") {
			in.Text = text[pos:]
		}
	}
	return imgateway.ParseRoleSetupText(in)
}
