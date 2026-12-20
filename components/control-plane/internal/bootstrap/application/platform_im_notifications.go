package application

import (
	"context"
	"errors"

	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type platformIMNotifications struct {
	source   imgateway.ConfigSource
	identity *iam.Service
}

func platformIMBotID(c imgateway.ChannelConfig) string {
	return automation.PlatformBotConnectorID(c.OrganizationID, c.Provider, c.TenantID, c.AppID, c.Domain)
}

func (n platformIMNotifications) Option(ctx context.Context, user string) (*deliveryTargetOption, error) {
	c, err := n.source.ResolveChannel(ctx)
	if err != nil || !c.Enabled {
		return nil, err
	}
	link, err := n.identity.LinkedIdentity(ctx, c.OrganizationID, c.Provider, user)
	if errors.Is(err, iam.ErrNotFound) || errors.Is(err, iam.ErrAuthenticationFailed) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if link.ConnectionID != c.OrganizationID+":"+c.Provider || link.ExternalTenantID != c.TenantID || link.Issuer != c.Domain {
		return nil, nil
	}
	return &deliveryTargetOption{Kind: "platformDirect", Label: "平台 IM 私聊", PlatformBotID: platformIMBotID(c), ExternalUserID: link.Subject}, nil
}

func (n platformIMNotifications) Check(ctx context.Context, workspace string, target automation.DeliverTarget) error {
	c, err := n.source.ResolveChannel(ctx)
	if err != nil {
		return err
	}
	if !c.Enabled || platformIMBotID(c) != target.PlatformBotID || target.ExternalChatID != "" || target.ExternalUserID == "" {
		return agents.ErrForbidden
	}
	p, err := n.identity.ResolveLinkedPrincipal(ctx, iam.ExternalIdentityReference{OrganizationID: c.OrganizationID, ConnectionID: c.OrganizationID + ":" + c.Provider, Provider: c.Provider, ExternalTenantID: c.TenantID, Issuer: c.Domain, Subject: target.ExternalUserID})
	if errors.Is(err, iam.ErrAuthenticationFailed) || err == nil && !p.CanAccessWorkspace(workspace) {
		return agents.ErrForbidden
	}
	return err
}

func configurePlatformIMDelivery(app *conversation.Application, bridge *larkAgentRunBridge, c imgateway.ChannelConfig) {
	app.SetPlatformFlowAuthorizer(func(ctx context.Context, payload imgateway.OutboxPayload) (conversation.ChatLocator, error) {
		scope := conversation.ChatLocator{Provider: c.Provider, TenantID: c.TenantID}
		if payload.PlatformBotID != platformIMBotID(c) || payload.ExternalChatID != "" || bridge == nil || bridge.service == nil {
			return scope, conversation.ErrForbidden
		}
		target := automation.DeliverTarget{PlatformBotID: payload.PlatformBotID, ExternalUserID: payload.ExternalUserID}
		if err := bridge.service.AuthorizePlatformDelivery(ctx, payload.WorkspaceID, payload.RunID, payload.ExecutionGeneration, target); err != nil {
			if errors.Is(err, agents.ErrForbidden) || errors.Is(err, agents.ErrInvalid) {
				return scope, conversation.ErrForbidden
			}
			return scope, err
		}
		return scope, nil
	})
}
