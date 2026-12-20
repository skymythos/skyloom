package autopilotim

import "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"

func desiredIMAgentVersion(agent autopilot.ManagedAgent) int {
	if agent.Channels.IMVersionMode == autopilot.VersionModePinned && agent.Channels.IMPinnedVersion > 0 {
		return agent.Channels.IMPinnedVersion
	}
	if agent.PublishedVersion != nil && *agent.PublishedVersion > 0 {
		return *agent.PublishedVersion
	}
	return 0
}

func requestedIMAgentVersion(agent autopilot.ManagedAgent) int {
	if agent.Channels.IMVersionMode == autopilot.VersionModePinned && agent.Channels.IMPinnedVersion > 0 {
		return agent.Channels.IMPinnedVersion
	}
	return 0
}

func sessionMatchesTargetVersion(agent autopilot.ManagedAgent, sess autopilot.Session) bool {
	target := desiredIMAgentVersion(agent)
	if target <= 0 {
		return true
	}
	return sess.AgentVersion == target
}

func (b *Bridge) shouldSwitchSessionVersion(conn autopilot.IMConnection, agent autopilot.ManagedAgent, sess autopilot.Session, source string) bool {
	if sessionMatchesTargetVersion(agent, sess) {
		return false
	}
	b.logger.Info(
		"autopilot IM session version mismatch, switching to target version",
		"source", source,
		"connection_id", conn.ID,
		"agent_id", conn.AgentID,
		"session_id", sess.ID,
		"session_version", sess.AgentVersion,
		"target_version", desiredIMAgentVersion(agent),
	)
	return true
}
