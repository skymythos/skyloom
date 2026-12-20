package agentsession

import (
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (m *Manager) modelQuestionInstructions() string {
	if m.cfg.Questions == nil {
		return ""
	}
	return codexQuestionInstructions
}
func (m *Manager) prepareModelCatalog(home, runtimeID string, model native.Model) error {
	return m.native.Prepare(home, runtimeID, model, m.modelQuestionInstructions())
}
