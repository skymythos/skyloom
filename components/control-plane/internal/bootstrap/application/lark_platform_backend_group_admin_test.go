package application

import (
	"errors"
	"strings"
	"testing"

	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestLarkPlatformBackendGroupAdminRequiresTrustedGroupScope(t *testing.T) {
	t.Parallel()
	identity, p := newLarkBackendIdentity(t)
	config := larkChannelBootstrap{Provider: "lark", OrganizationID: "org", TenantID: "tenant", AppID: "app", Domain: "https://open.feishu.cn"}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, External: larkIdentityResolver{config: config}}}
	actor := botchannel.Actor{UserID: p.SubjectID}
	base := botchannel.Session{Group: true, UserID: p.SubjectID, Provider: config.Provider, TenantID: config.TenantID, ChatID: "group"}
	event := botchannel.Event{Group: true, Provider: config.Provider, TenantID: config.TenantID, ChatID: "group"}
	for _, test := range []struct {
		name          string
		event         *botchannel.Event
		group         bool
		args          []string
		wantForbidden bool
		wantHint      string
	}{
		{name: "private", event: &event, args: []string{"target"}, wantHint: "群内"},
		{name: "missing-event", group: true, args: []string{"target"}, wantHint: "群内"},
		{name: "missing-argument", event: &event, group: true, wantHint: "/group-admin"},
		{name: "extra-argument", event: &event, group: true, args: []string{"target", "other"}, wantHint: "/group-admin"},
		{name: "wrong-chat", event: &botchannel.Event{Group: true, Provider: config.Provider, TenantID: config.TenantID, ChatID: "other"}, group: true, args: []string{"target"}, wantForbidden: true},
		{name: "wrong-tenant", event: &botchannel.Event{Group: true, Provider: config.Provider, TenantID: "other", ChatID: "group"}, group: true, args: []string{"target"}, wantForbidden: true},
		{name: "wrong-bot", event: &botchannel.Event{Group: true, Provider: config.Provider, TenantID: config.TenantID, ChatID: "group", PlatformBotID: "foreign-installation"}, group: true, args: []string{"target"}, wantForbidden: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			session := base
			session.Group = test.group
			result, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "group-admin", Args: test.args, Event: test.event})
			if test.wantForbidden {
				if !errors.Is(err, conversation.ErrForbidden) {
					t.Fatalf("error=%v", err)
				}
				return
			}
			if err != nil || !strings.Contains(result.Text, test.wantHint) || result.Execution != nil {
				t.Fatalf("result=%#v error=%v", result, err)
			}
		})
	}
	for _, botID := range []string{"", automation.PlatformBotConnectorID(config.OrganizationID, config.Provider, config.TenantID, config.AppID, config.Domain)} {
		event.PlatformBotID = botID
		// nil领域服务返回ErrInvalid，证明空BotID与正确BotID均能通过入口校验，不借用平台管理员布尔值。
		if _, err := backend.Process(t.Context(), actor, base, botchannel.Input{Command: "group-admin", Args: []string{"target"}, Event: &event}); !errors.Is(err, groups.ErrInvalid) {
			t.Fatalf("valid group scope bot=%q error=%v", botID, err)
		}
	}
}
