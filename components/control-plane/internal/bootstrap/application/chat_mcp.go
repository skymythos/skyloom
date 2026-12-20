package application

import (
	"context"

	integrations "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type mcpAssetPolicyReader = integrations.MCPAssetPolicyReader

type chatMCPResolver struct {
	configurations installationRuntimeResolver
	assets         mcpAssetPolicyReader
}

// ResolveRuntime owns current authorization and encrypted immutable snapshots.
// The rendered payload remains transient; only selection identities reach Chat.
func (r chatMCPResolver) ResolveSelectedMCP(ctx context.Context, p iam.Principal, workspaceID, useID string, selection *artifactruntime.Selection) ([]native.MCPServer, error) {
	if selection == nil {
		return nil, nil
	}
	if !integrations.ValidSelectedMCP(selection) || r.configurations == nil {
		return nil, workspaceagent.ErrInvalid
	}
	if len(selection.Artifacts) == 0 {
		return []native.MCPServer{}, nil
	}
	payload, err := r.configurations.ResolveRuntime(ctx, p, workspaceID, useID, selection)
	if err != nil {
		return nil, workspaceagent.ErrCapabilityUnavailable
	}
	servers := make([]native.MCPServer, 0, len(payload.Configurations))
	for _, configuration := range payload.Configurations {
		server, err := integrations.SelectedMCPServer(configuration)
		if err != nil {
			return nil, err
		}
		integrations.ApplyMarketplaceMCPPolicyHints(ctx, r.assets, configuration.Binding.ID, &server)
		servers = append(servers, server)
	}
	return servers, nil
}
