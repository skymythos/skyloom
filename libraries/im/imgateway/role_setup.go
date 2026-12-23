package imgateway

import (
	"context"
	"strings"
)

// RoleSetupCard 是角色 Bot 的工作选择投影；选项值只有服务端快照内的局部编号。
// Token 定位持久交互，不授予权限，回调仍须证明连接和原 IM 操作者。
type RoleSetupCard struct {
	Title   string            `json:"title"`
	Prompt  string            `json:"prompt"`
	Token   string            `json:"token"`
	Options []RoleSetupOption `json:"options"`
}

type RoleSetupOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

func (c *RoleSetupCard) Valid() bool {
	if c == nil || c.Title == "" || c.Prompt == "" || c.Token == "" || len(c.Token) > 128 || len(c.Options) == 0 || len(c.Options) > 100 {
		return false
	}
	seen := map[string]bool{}
	for _, o := range c.Options {
		if o.Value == "" || len(o.Value) > 128 || o.Label == "" || len([]rune(o.Label)) > 75 || seen[o.Value] {
			return false
		}
		seen[o.Value] = true
	}
	return true
}

type RoleSetupAction struct {
	// TextCommand 仅由支持文本选择的可信适配器设置，MessageID 是本次入站消息。
	TextCommand                                         bool
	Role                                                RoleIngress
	Provider, ChatID, MessageID, SenderID, Token, Value string
	// CardTaskID 由企微原生卡片回调提供，MessageID 仍是本次事件 ID。ChatType 用于复核原受众。
	CardTaskID string
	ChatType   ChatType
}

func (a RoleSetupAction) Valid() bool {
	active, err := a.Role.Mode()
	if err != nil || !active {
		return false
	}
	if a.CardTaskID != "" && (a.Provider != "wecom" || a.TextCommand || a.CardTaskID != a.Token || !validSetupChatType(a.ChatType)) {
		return false
	}
	for _, s := range []string{a.Provider, a.ChatID, a.MessageID, a.SenderID, a.Token, a.Value} {
		if strings.TrimSpace(s) != s || s == "" || len(s) > 256 {
			return false
		}
	}
	return true
}

func validSetupChatType(chatType ChatType) bool {
	return chatType == ChatTypeDirect || chatType == ChatTypeGroup
}

type RoleSetupHandler interface {
	HandleRoleSetup(context.Context, RoleSetupAction) error
}
