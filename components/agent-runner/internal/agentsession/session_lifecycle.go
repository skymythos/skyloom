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

func (m *Manager) ActiveWorkingDirectory(workspaceID string) string {
	if m == nil || workspaceID == "" {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if dir := m.activeLiveWorkDirLocked(workspaceID); dir != "" {
		return dir
	}
	return m.latestStoredWorkDirLocked(workspaceID)
}

func (m *Manager) activeLiveWorkDirLocked(workspaceID string) string {
	var bestDir string
	var bestTime int64
	var bestBusy bool
	for _, rt := range m.live {
		workDir, busy, used := m.runtimeWorkDirLocked(rt, workspaceID)
		if workDir == "" || (!busy && bestBusy) || (busy == bestBusy && used < bestTime) {
			continue
		}
		bestBusy = busy
		bestTime = used
		bestDir = workDir
	}
	return bestDir
}

func (m *Manager) runtimeWorkDirLocked(rt *runtime, workspaceID string) (string, bool, int64) {
	if rt == nil || rt.workspaceID != workspaceID {
		return "", false, 0
	}
	rt.mu.Lock()
	busy := rt.busy
	used := rt.lastUsed.UnixNano()
	workDir := activeTurnWorkDir(rt.current)
	rt.mu.Unlock()
	if workDir != "" {
		return workDir, busy, used
	}
	if c := m.state.Conversations[key(rt.workspaceID, rt.conversationID, rt.memberID)]; c != nil {
		return c.WorkingDirectory, busy, used
	}
	return "", busy, used
}

func activeTurnWorkDir(turn *activeTurn) string {
	if turn == nil {
		return ""
	}
	turn.mu.Lock()
	defer turn.mu.Unlock()
	return turn.workDir
}

func (m *Manager) latestStoredWorkDirLocked(workspaceID string) string {
	for _, c := range m.state.Conversations {
		if c != nil && c.WorkspaceID == workspaceID && c.WorkingDirectory != "" {
			return c.WorkingDirectory
		}
	}
	return ""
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
