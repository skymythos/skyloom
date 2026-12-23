package application

import (
	"context"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// platformBotEventLookup 从实际持有长连接的同一配置派生事件来源，角色 Bot 不参与此目录。
type platformBotEventLookup struct{ service enterpriseconnector.Service }

func (lookup platformBotEventLookup) PlatformBot(ctx context.Context) (*automation.PlatformBotEventSource, error) {
	if lookup.service == nil {
		return nil, nil
	}
	c, err := lookup.service.ResolveMessageChannel(ctx, iam.DefaultOrganizationID)
	if err != nil || !c.MessageEnabled {
		return nil, err
	}
	return &automation.PlatformBotEventSource{ID: automation.PlatformBotConnectorID(c.OrganizationID, c.ID, c.ExternalTenantID, c.AppID, larkAPIDomain(c.Region, c.ID)), Name: "Lark IM", Provider: "lark", Enabled: true}, nil
}

func (lookup platformBotEventLookup) DescribeEnabled(ctx context.Context, id string) (string, bool, error) {
	if !automation.IsPlatformBotConnector(id) {
		return "", false, nil
	}
	source, err := lookup.PlatformBot(ctx)
	if err != nil || source == nil || source.ID != id {
		return "", false, err
	}
	return source.Provider, source.Enabled, nil
}
