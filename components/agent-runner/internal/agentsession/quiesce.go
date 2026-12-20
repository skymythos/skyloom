package agentsession

import (
	"context"
	"errors"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
)

func (m *Manager) threadExecutionContext(ctx context.Context, workspace, conversation, directory string) (context.Context, error) {
	if m.cfg.ResolveThreadWorkspace == nil {
		return ctx, nil
	}
	root, err := m.cfg.ResolveThreadWorkspace(ctx, workspace, conversation)
	if err != nil {
		return nil, err
	}
	if root == "" {
		return ctx, nil
	}
	if root != directory {
		return nil, processes.ErrUnavailable
	}
	return ctx, nil
}

type conversationRun struct {
	scope  string
	cancel context.CancelFunc
	done   chan struct{}
}

func (m *Manager) beginConversationRun(ctx context.Context, workspace, conversation string) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return ctx, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := key(workspace, conversation)
	if m.closed || m.quiescingConversations[id] {
		return ctx, nil, processes.ErrBusy
	}
	if m.conversationRuns == nil {
		m.conversationRuns = map[string]int{}
	}
	m.conversationRuns[id]++
	if m.conversationAttempts == nil {
		m.conversationAttempts = map[*conversationRun]struct{}{}
	}
	bounded, cancel := context.WithCancel(ctx)
	attempt := &conversationRun{scope: id, cancel: cancel, done: make(chan struct{})}
	m.conversationAttempts[attempt] = struct{}{}
	var once sync.Once
	return bounded, func() {
		once.Do(func() {
			cancel()
			m.mu.Lock()
			defer m.mu.Unlock()
			delete(m.conversationAttempts, attempt)
			m.conversationRuns[id]--
			if m.conversationRuns[id] == 0 {
				delete(m.conversationRuns, id)
			}
			close(attempt.done)
		})
	}, nil
}

// QuiesceConversation 的准入覆盖整个 Run，包括目录解析与排队，不能晚到重启旧工作目录。
func (m *Manager) QuiesceConversation(ctx context.Context, workspace, conversation string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	id := key(workspace, conversation)
	if m.closed || m.quiescingConversations[id] || m.conversationRuns[id] != 0 {
		m.mu.Unlock()
		return nil, processes.ErrBusy
	}
	runtimes, err := m.idleConversationRuntimes(workspace, conversation)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if m.quiescingConversations == nil {
		m.quiescingConversations = map[string]bool{}
	}
	m.quiescingConversations[id] = true
	m.mu.Unlock()
	var once sync.Once
	release := func() {
		once.Do(func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			delete(m.quiescingConversations, id)
		})
	}
	if err = m.StopConversationSidecars(ctx, workspace, conversation); err != nil {
		release()
		return nil, err
	}
	for _, native := range runtimes {
		if err = stopIdleConversationRuntime(ctx, native); err != nil {
			release()
			return nil, errors.Join(processes.ErrUnavailable, err)
		}
		m.forgetStoppedRuntime(native)
	}
	return release, nil
}

func (m *Manager) idleConversationRuntimes(workspace, conversation string) ([]*runtime, error) {
	var runtimes []*runtime
	for _, native := range m.live {
		if native.workspaceID != workspace || native.conversationID != conversation {
			continue
		}
		if native.busy {
			return nil, processes.ErrBusy
		}
		if err := native.prepareWorkspaceEdit(); err != nil {
			return nil, err
		}
		runtimes = append(runtimes, native)
	}
	return runtimes, nil
}

func stopIdleConversationRuntime(ctx context.Context, native *runtime) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	native.mu.Lock()
	killProcessGroup(native.command)
	native.mu.Unlock()
	select {
	case <-native.exited:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) forgetStoppedRuntime(native *runtime) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := key(native.workspaceID, native.conversationID, native.memberID)
	if m.live[id] == native {
		delete(m.live, id)
	}
	delete(m.startingRuntimes, native)
}
