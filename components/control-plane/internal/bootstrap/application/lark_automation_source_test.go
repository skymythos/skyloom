package application

import (
	"context"
	"errors"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type automationSourceFixture struct{ active bool }

func (f *automationSourceFixture) AutomationSourceActive(context.Context, string) (bool, error) {
	return f.active, nil
}

func TestPlatformAutomationGroupBypassesSharedChat(t *testing.T) {
	t.Parallel()
	store := &platformChannelStore{}
	channel := &larkPlatformChannel{store: store}
	config := larkChannelBootstrap{OrganizationID: "org", Provider: "lark", TenantID: "tenant", AppID: "app"}
	in := platformInbound(conversation.ChatTypeGroup, "/automation run 代码审查 PR\n正文")
	in.MentionedBot = true
	_, handled, err := channel.hook(config)(t.Context(), in)
	if err != nil || !handled || len(store.enqueued) != 1 {
		t.Fatalf("%v %v %#v", handled, err, store.enqueued)
	}
	want := automation.PlatformBotConnectorID("org", "lark", "tenant", "app", "")
	if store.enqueued[0].PlatformBotID != want {
		t.Fatal(store.enqueued[0])
	}
}

type platformConfigFixture struct {
	enterpriseconnector.Service
	config enterpriseconnector.MessageChannelConfig
	err    error
}

func (f *platformConfigFixture) ResolveMessageChannel(context.Context, string) (enterpriseconnector.MessageChannelConfig, error) {
	return f.config, f.err
}

func TestPlatformEventSourceUsesMessageConfiguration(t *testing.T) {
	t.Parallel()
	f := &platformConfigFixture{config: enterpriseconnector.MessageChannelConfig{ProviderConfig: enterpriseconnector.ProviderConfig{OrganizationID: "org", ID: "lark", AppID: "app", ExternalTenantID: "tenant", MessageEnabled: true}}}
	lookup := platformBotEventLookup{service: f}
	a, err := lookup.PlatformBot(t.Context())
	if err != nil || a == nil {
		t.Fatal(a, err)
	}
	if provider, enabled, err := lookup.DescribeEnabled(t.Context(), a.ID); err != nil || provider != "lark" || !enabled {
		t.Fatal(provider, enabled, err)
	}
	if provider, enabled, err := lookup.DescribeEnabled(t.Context(), "role-bot"); err != nil || provider != "" || enabled {
		t.Fatal(provider, enabled, err)
	}
	f.config.Region = enterpriseconnector.ProviderRegionFeishu
	if provider, enabled, err := lookup.DescribeEnabled(t.Context(), a.ID); err != nil || provider != "" || enabled {
		t.Fatal("region changed without replacing source", provider, enabled, err)
	}
	f.config.Region = enterpriseconnector.ProviderRegionLark
	f.config.Revision++
	f.config.AppSecret = "rotated"
	b, err := lookup.PlatformBot(t.Context())
	if err != nil || b.ID != a.ID {
		t.Fatal(b, err)
	}
	f.config.AppID = "different"
	provider, enabled, err := lookup.DescribeEnabled(t.Context(), a.ID)
	if err != nil || provider != "" || enabled {
		t.Fatal(provider, enabled, err)
	}
	f.config.MessageEnabled = false
	if source, err := lookup.PlatformBot(t.Context()); source != nil || err != nil {
		t.Fatal(source, err)
	}
	f.err = errors.New("database unavailable")
	if _, err := lookup.PlatformBot(t.Context()); err == nil {
		t.Fatal("hidden read failure")
	}
}

func TestPlatformAutomationReplyCannotMoveToAnotherApplication(t *testing.T) {
	t.Parallel()
	f := &platformConfigFixture{config: enterpriseconnector.MessageChannelConfig{ProviderConfig: enterpriseconnector.ProviderConfig{OrganizationID: "org", ID: "lark", AppID: "old-app", ExternalTenantID: "tenant", MessageEnabled: true}}}
	source, err := (platformBotEventLookup{service: f}).PlatformBot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	bridge := &larkAgentRunBridge{service: &agentsservice.Service{Connectors: newConnectorEventLookup(nil, nil, f)}}
	b := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{AutomationSource: bridge}}
	sender := &guardedSpeakerSender{}
	guard := larkPlatformGuard{Backend: b, sender: sender}
	reply := botchannel.Reply{Event: botchannel.Event{PlatformBotID: source.ID}}
	if err := guard.SendBotReply(t.Context(), reply); err != nil || sender.calls != 1 {
		t.Fatal(err, sender.calls)
	}
	f.config.AppID = "new-app"
	if err := guard.SendBotReply(t.Context(), reply); err != nil || sender.calls != 1 {
		t.Fatal("old reply moved to new app", err, sender.calls)
	}
	f.err = errors.New("configuration unavailable")
	if err := guard.SendBotReply(t.Context(), reply); err == nil || sender.calls != 1 {
		t.Fatal(err, sender.calls)
	}
	if source, err := (platformBotEventLookup{}).PlatformBot(t.Context()); source != nil || err != nil {
		t.Fatal(source, err)
	}
}
