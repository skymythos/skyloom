package imgateway

import "strings"

const roleSetupCommand = "/sky-setup "

// RenderRoleSetupText 给没有原生选择器的渠道提供可提交选项；令牌不授予资源权限。
func RenderRoleSetupText(card *RoleSetupCard) (string, error) {
	if !card.Valid() {
		return "", ErrInvalid
	}
	var out strings.Builder
	out.WriteString(card.Title + "\n" + card.Prompt)
	for _, option := range card.Options {
		out.WriteString("\n\n" + option.Label + "\n" + roleSetupCommand + card.Token + " " + option.Value)
	}
	out.WriteString("\n\n请发送所选项下的完整命令；在群里发送时请同时 @ Bot。只有你本人可以完成本次选择。")
	return out.String(), nil
}

// ParseRoleSetupText 必须在适配器核验供应商身份后调用。handled 为真时即使动作无效也不交给模型。
func ParseRoleSetupText(event InboundEvent) (RoleSetupAction, bool) {
	text := strings.TrimSpace(event.Text)
	if event.Provider != "wecom" && event.Provider != "dingtalk" || !strings.HasPrefix(text, strings.TrimSpace(roleSetupCommand)) {
		return RoleSetupAction{}, false
	}
	parts := strings.Fields(text)
	if len(parts) != 3 || parts[0] != strings.TrimSpace(roleSetupCommand) || !event.Valid() || event.SenderKind != SenderKindUser || event.ChatType == ChatTypeGroup && !event.MentionedBot {
		return RoleSetupAction{}, true
	}
	action := RoleSetupAction{TextCommand: true, Role: event.RoleIngress(), Provider: event.Provider, ChatID: event.ExternalChatID, MessageID: event.ExternalMessageID, SenderID: event.SenderExternalID, Token: parts[1], Value: parts[2]}
	return action, true
}
