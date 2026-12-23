package agentsession

import (
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

func (native *runtime) prepareWorkspaceEdit() error {
	select {
	case <-native.exited:
		return nil
	default:
	}
	if native.session == nil || !native.session.CanResume() {
		return processes.ErrResumeUnsupported
	}
	return nil
}

func (m *Manager) prepareHome(c *conversation, in agentbotv1.RunRequest) error {
	var err error
	if len(in.LarkCLI) > 0 && in.Model.SubscriptionRevision == "" {
		err = systemskills.PrepareHomeWithLark(c.Home, in.RuntimeID)
	} else {
		err = prepareNativeConfigDirectories(c.Home)
	}
	if err != nil {
		return err
	}
	if in.LocalCLI == nil && in.Model.SubscriptionRevision == "" {
		return m.prepareModelCatalog(c.Home, in.RuntimeID, in.Model)
	}
	return nil
}
