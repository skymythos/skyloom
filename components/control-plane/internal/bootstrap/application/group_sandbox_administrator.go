package application

import (
	"context"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (b *groupChatIM) transferAdministrator(ctx context.Context, bootstrap larkChannelBootstrap, from iam.Principal, externalChatID, targetUserID string) error {
	if b == nil || b.groups == nil || b.identity == nil || externalChatID == "" || targetUserID == "" {
		return groups.ErrInvalid
	}
	channel := groups.Channel{NamespaceID: groups.ChannelNamespace(bootstrap.Provider, bootstrap.OrganizationID, bootstrap.TenantID),
		Provider: bootstrap.Provider, InstallationID: b.installation(bootstrap), ExternalGroupID: externalChatID}
	id, _, err := b.groups.ResolveChannel(ctx, channel)
	if err != nil {
		return err
	}
	current, err := b.activeAdministratorPrincipal(ctx, from.SubjectID)
	if err != nil {
		return err
	}
	target, err := b.activeAdministratorPrincipal(ctx, targetUserID)
	if err != nil {
		return err
	}
	return b.groups.TransferAdministrator(ctx, current, target, id)
}

func (b *groupChatIM) activeAdministratorPrincipal(ctx context.Context, userID string) (iam.Principal, error) {
	principal, err := b.identity.ResolveActivePrincipal(ctx, userID)
	if err != nil || principal.SubjectID != userID {
		return iam.Principal{}, groups.ErrForbidden
	}
	return principal, nil
}
