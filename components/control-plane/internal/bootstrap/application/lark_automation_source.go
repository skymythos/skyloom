package application

import (
	"context"
	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
)

type larkAutomationSource interface {
	AutomationSourceActive(context.Context, string) (bool, error)
}

func (b *larkAgentRunBridge) AutomationSourceActive(ctx context.Context, id string) (bool, error) {
	if b == nil || b.service == nil || b.service.Connectors == nil {
		return false, agents.ErrUnavailable
	}
	provider, enabled, err := b.service.Connectors.ResolveEventConnector(ctx, id)
	return provider == "lark" && enabled, err
}

// CanDeliverAutomation 复核原平台 Bot，禁止更换应用后接管回复。
func (b *larkPlatformBackend) CanDeliverAutomation(ctx context.Context, id string) (bool, error) {
	if b.AutomationSource == nil {
		return false, agents.ErrUnavailable
	}
	return b.AutomationSource.AutomationSourceActive(ctx, id)
}
