package agentsession

import (
	"context"
	"errors"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// Local probes use the confirmed executable and login home. They never receive
// a gateway credential or load the primary conversation's native session.
func (m *Manager) sidecarEnvironment(ctx context.Context, input native.SidecarRunRequest, home string) ([]string, error) {
	if input.LocalCLI != nil {
		if m.cfg.LocalCLIEnvironment == nil {
			return nil, errors.New("local CLI configuration unavailable")
		}
		return m.cfg.LocalCLIEnvironment(ctx, native.RunRequest{WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, RuntimeID: input.RuntimeID, RuntimeGeneration: input.RuntimeGeneration, LocalCLI: input.LocalCLI, Model: input.Model, ActionMode: "confirm_each"})
	}
	if err := m.prepareModelCatalog(home, input.RuntimeID, input.Model); err != nil {
		return nil, err
	}
	return m.nativeProcessEnvironment(home, input.RuntimeID, input.Model, nil), nil
}
