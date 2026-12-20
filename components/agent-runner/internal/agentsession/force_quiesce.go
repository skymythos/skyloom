package agentsession

import (
	"context"
	"errors"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
)

// ForceQuiesceConversation 为永久删除封禁新执行，取消并等待已受理 Run，杀死目标原生进程。
// 返回的预约须覆盖数据清理；取消或停止失败会释放预约，由持久删除意图继续阻止新执行。
func (m *Manager) ForceQuiesceConversation(ctx context.Context, workspace, conversation string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	attempts, runtimes, release, err := m.reserveForcedConversation(workspace, conversation)
	if err != nil {
		return nil, err
	}
	for _, attempt := range attempts {
		attempt.cancel()
	}
	// Run 可能正在等原生 CLI 的响应，必须先杀进程，再等待 Run 的清理退出。
	for _, native := range runtimes {
		// command 在 runtime 发布到 live 前完成赋值，之后不再替换；Prompt 长期持有
		// native.mu，强制终止不能等待该锁，否则不响应取消的 Prompt 永远无法被 kill。
		killProcessGroup(native.command)
	}
	if err = m.StopConversationSidecars(ctx, workspace, conversation); err == nil {
		err = waitConversationRuns(ctx, attempts)
	}
	if err == nil {
		err = m.stopForcedConversationRuntimes(ctx, workspace, conversation)
	}
	if err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (m *Manager) reserveForcedConversation(workspace, conversation string) ([]*conversationRun, []*runtime, func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := key(workspace, conversation)
	if m.closed || m.quiescingConversations[id] {
		return nil, nil, nil, processes.ErrBusy
	}
	if m.quiescingConversations == nil {
		m.quiescingConversations = map[string]bool{}
	}
	m.quiescingConversations[id] = true
	var attempts []*conversationRun
	for attempt := range m.conversationAttempts {
		if attempt.scope == id {
			attempts = append(attempts, attempt)
		}
	}
	runtimes := m.conversationRuntimesLocked(workspace, conversation)
	release := sync.OnceFunc(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.quiescingConversations, id)
	})
	return attempts, runtimes, release, nil
}

func waitConversationRuns(ctx context.Context, attempts []*conversationRun) error {
	for _, attempt := range attempts {
		select {
		case <-attempt.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (m *Manager) stopForcedConversationRuntimes(ctx context.Context, workspace, conversation string) error {
	m.mu.Lock()
	runtimes := m.conversationRuntimesLocked(workspace, conversation)
	m.mu.Unlock()
	for _, native := range runtimes {
		if err := stopIdleConversationRuntime(ctx, native); err != nil {
			return errors.Join(processes.ErrUnavailable, err)
		}
		m.forgetStoppedRuntime(native)
	}
	return nil
}

func (m *Manager) conversationRuntimesLocked(workspace, conversation string) []*runtime {
	var runtimes []*runtime
	for _, native := range m.live {
		if native.workspaceID == workspace && native.conversationID == conversation {
			runtimes = append(runtimes, native)
		}
	}
	for native := range m.startingRuntimes {
		if native.workspaceID == workspace && native.conversationID == conversation {
			runtimes = append(runtimes, native)
		}
	}
	return runtimes
}
