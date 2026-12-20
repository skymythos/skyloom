package imgateway

import (
	"strings"
	"testing"
)

func TestRoleSetupTextHasExecutableScopedOptions(t *testing.T) {
	card := &RoleSetupCard{Title: "选择工作环境", Prompt: "仅使用本人资源", Token: "random-token", Options: []RoleSetupOption{{Value: "1", Label: "工作区 A"}, {Value: "2", Label: "工作区 B"}}}
	text, err := RenderRoleSetupText(card)
	if err != nil || !strings.Contains(text, "/sky-setup random-token 1") || !strings.Contains(text, "/sky-setup random-token 2") {
		t.Fatal(text, err)
	}
	for _, provider := range []string{"wecom", "dingtalk"} {
		event := InboundEvent{Provider: provider, TenantID: "scope", ExternalChatID: "group", EventID: "event", ExternalMessageID: "actual-command", ExternalThreadID: "actual-command", SenderExternalID: "member", SenderKind: SenderKindUser, ChatType: ChatTypeGroup, MentionedBot: true, Text: "/sky-setup random-token 1", ConnectionID: "connection", ManagedAgentID: "role", ExternalScope: "scope", ReceiverExternalBotID: "bot", BindingGeneration: 1}
		action, handled := ParseRoleSetupText(event)
		if !handled || !action.Valid() || !action.TextCommand || action.MessageID != event.ExternalMessageID || action.Token != card.Token || action.Role != event.RoleIngress() {
			t.Fatal("authenticated action changed", action, handled)
		}
		event.MentionedBot = false
		if invalid, matched := ParseRoleSetupText(event); !matched || invalid.Valid() {
			t.Fatal("ordinary group text became action", invalid, matched)
		}
		event.MentionedBot, event.Text = true, "/sky-setup broken"
		if invalid, matched := ParseRoleSetupText(event); !matched || invalid.Valid() {
			t.Fatal("malformed setup command escaped control path", invalid, matched)
		}
		event.MentionedBot, event.Text = true, "/fusion-setup random-token 1"
		if legacy, matched := ParseRoleSetupText(event); matched || legacy.Valid() {
			t.Fatal("legacy /fusion-setup command must not be accepted", legacy, matched)
		}
	}
	if _, err := RenderRoleSetupText(nil); err == nil {
		t.Fatal("invalid setup rendered")
	}
}
