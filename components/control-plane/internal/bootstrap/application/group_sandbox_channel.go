package application

import (
	"context"

	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type groupChannelPurgeStore interface {
	Dissolve(context.Context, bot.GroupPurge) error
	PendingGroupPurges(context.Context, int) ([]bot.GroupPurge, error)
	DeleteGroupChat(context.Context, string, string, string) error
	CompleteGroupPurge(context.Context, bot.GroupPurge) error
}

func (channel *larkPlatformChannel) groupLifecycle(bootstrap larkChannelBootstrap) func(context.Context, imgateway.GroupLifecycleEvent) error {
	return func(ctx context.Context, event imgateway.GroupLifecycleEvent) error {
		if event.Provider != bootstrap.Provider || event.TenantID != bootstrap.TenantID || event.AppID != bootstrap.AppID || event.ExternalChatID == "" {
			return imgateway.ErrForbidden
		}
		switch event.Kind {
		case imgateway.GroupLifecycleBotAdded:
			return nil
		case imgateway.GroupLifecycleBotRemoved:
			if channel.onBotRemoved == nil {
				return imgateway.ErrForbidden
			}
			return channel.onBotRemoved(ctx, bootstrap, event)
		case imgateway.GroupLifecycleDisbanded:
		default:
			return imgateway.ErrForbidden
		}
		if channel.groupChats == nil || channel.groupChats.groups == nil {
			return imgateway.ErrForbidden
		}
		store, ok := channel.store.(groupChannelPurgeStore)
		if !ok {
			return imgateway.ErrForbidden
		}
		c := groups.Channel{NamespaceID: groups.ChannelNamespace(bootstrap.Provider, bootstrap.OrganizationID, bootstrap.TenantID),
			Provider: bootstrap.Provider, InstallationID: channel.groupChats.installation(bootstrap), ExternalGroupID: event.ExternalChatID}
		// Persist the exact channel before domain confirmation, so a crash in
		// either phase leaves a replayable request without retaining chat content.
		if err := store.Dissolve(ctx, bot.GroupPurge{Provider: c.Provider, TenantID: bootstrap.TenantID, ChatID: c.ExternalGroupID, NamespaceID: c.NamespaceID, InstallationID: c.InstallationID}); err != nil {
			return err
		}
		_, err := channel.groupChats.groups.ConfirmChannelDissolved(ctx, c)
		return err
	}
}

func (channel *larkPlatformChannel) messageLifecycle(bootstrap larkChannelBootstrap) func(context.Context, imgateway.MessageLifecycleEvent) error {
	return func(ctx context.Context, event imgateway.MessageLifecycleEvent) error {
		if event.Kind != imgateway.MessageLifecycleRecalled || event.Provider != bootstrap.Provider || event.TenantID != bootstrap.TenantID || event.AppID != bootstrap.AppID || event.ExternalChatID == "" || event.ExternalMessageID == "" {
			return imgateway.ErrForbidden
		}
		if channel.onMessageRecalled == nil {
			return nil
		}
		return channel.onMessageRecalled(ctx, bootstrap, event)
	}
}
