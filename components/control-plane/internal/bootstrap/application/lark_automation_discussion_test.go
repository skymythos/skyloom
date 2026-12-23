package application

import (
	"errors"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"strings"
	"testing"
)

func TestAutomationRootTextPreservesCommandBody(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, text, want string
	}{
		{"command", "/automation repair 保留取消和重试测试", "保留取消和重试测试"},
		{"run command", "/automation run 修复流程", "修复流程"},
		{"single word request", "/automation repair", "repair"},
		{"verbatim body", "/AUTOMATION repair 多行  \"引用\"\\path\n下一行  ", "多行  \"引用\"\\path\n下一行  "},
		{"discussion", "同时覆盖超时恢复", "同时覆盖超时恢复"},
		{"invalid command", "/automation run", "/automation run"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := automationRootText(test.text); got != test.want {
				t.Fatalf("root text = %q, want %q", got, test.want)
			}
		})
	}
}

func TestAutomationPlanRootAndConfirmationShareDiscussionDigest(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"lark", "feishu"} {
		t.Run(provider, func(t *testing.T) { testAutomationDiscussionConfirmation(t, provider) })
	}
}

func testAutomationDiscussionConfirmation(t *testing.T, provider string) {
	bridge, _, p, c := groupIMFixture(t, provider)
	backend := &larkPlatformBackend{}
	backend.GroupChats, backend.External = bridge, larkIdentityResolver{config: c}
	event := conversation.InboundEvent{Provider: c.Provider, TenantID: c.TenantID, ExternalChatID: "im-group", ExternalMessageID: "root", SenderExternalID: "trusted-sender", ChatType: conversation.ChatTypeGroup, Text: "/automation plan repair 保留取消和重试测试"}
	if err := bridge.collectAutomation(t.Context(), c, event); err != nil {
		t.Fatal(err)
	}
	origin := &automation.MessageOrigin{AppID: c.AppID, Provider: c.Provider, ConnectionID: c.ConnectionID, TenantID: c.TenantID, ChatID: event.ExternalChatID, RootMessageID: "root", MessageID: "root", Group: true}
	text, digest, err := backend.automationDiscussion(t.Context(), p, "workspace", origin)
	if err != nil || !strings.Contains(text, "保留取消和重试测试") {
		t.Fatal(text, err)
	}
	event.ExternalMessageID, event.ExternalThreadID, event.Text = "confirm", "root", "/automation run plan-123"
	if err = bridge.collectAutomation(t.Context(), c, event); err != nil {
		t.Fatal(err)
	}
	origin.MessageID = "confirm"
	again, confirmed, err := backend.automationDiscussion(t.Context(), p, "workspace", origin)
	if err != nil || confirmed != digest || again != text {
		t.Fatalf("unchanged discussion rejected: %q %q %v", text, again, err)
	}
	event.ExternalMessageID, event.Text = "decision", "同时覆盖超时恢复"
	if err = bridge.collectAutomation(t.Context(), c, event); err != nil {
		t.Fatal(err)
	}
	origin.MessageID = "decision"
	_, changed, err := backend.automationDiscussion(t.Context(), p, "workspace", origin)
	if err != nil || changed == digest {
		t.Fatal("new decision not detected", err)
	}
}

func TestAutomationDiscussionDoesNotDropUnsupportedOriginalMaterial(t *testing.T) {
	t.Parallel()
	bridge, _, p, c := groupIMFixture(t)
	backend := &larkPlatformBackend{}
	backend.GroupChats, backend.External = bridge, larkIdentityResolver{config: c}
	event := conversation.InboundEvent{Provider: c.Provider, TenantID: c.TenantID, ExternalChatID: "im-group", ExternalMessageID: "unsupported-root", SenderExternalID: "trusted-sender", ChatType: conversation.ChatTypeGroup, Text: "/automation plan repair 附件需求", UnsupportedContent: true}
	if err := bridge.collectAutomation(t.Context(), c, event); err != nil {
		t.Fatal(err)
	}
	origin := &automation.MessageOrigin{AppID: c.AppID, Provider: c.Provider, ConnectionID: c.ConnectionID, TenantID: c.TenantID, ChatID: event.ExternalChatID, RootMessageID: event.ExternalMessageID, MessageID: event.ExternalMessageID, Group: true}
	if _, _, err := backend.automationDiscussion(t.Context(), p, "workspace", origin); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal("incomplete root silently accepted", err)
	}
}
