package agentsession

import (
	"context"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (m *Manager) selectThinking(ctx context.Context, rt *runtime, selection *agentbotv1.ThinkingSelection) error {
	return rt.session.SelectThinking(ctx, selection)
}
