package agentsession

import (
	"context"
	"errors"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
)

type sidecarAttempt struct {
	scope  string
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// beginSidecarAttempt 在目录解析前登记临时执行，使父级停止也能收敛尚未启动的进程。
func (m *Manager) beginSidecarAttempt(ctx context.Context, workspace, conversation string) (context.Context, func(error), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := key(workspace, conversation)
	if m.closed || m.quiescingConversations[id] || m.stoppingSidecars[id] > 0 {
		return nil, nil, processes.ErrBusy
	}
	if m.sidecarAttempts == nil {
		m.sidecarAttempts = map[*sidecarAttempt]struct{}{}
	}
	bounded, cancel := context.WithCancel(ctx)
	a := &sidecarAttempt{scope: id, cancel: cancel, done: make(chan struct{})}
	m.sidecarAttempts[a] = struct{}{}
	var once sync.Once
	finish := func(err error) {
		once.Do(func() {
			cancel()
			m.mu.Lock()
			defer m.mu.Unlock()
			a.err = err
			delete(m.sidecarAttempts, a)
			close(a.done)
		})
	}
	return bounded, finish, nil
}

// StopConversationSidecars 暂停指定父会话的新临时执行，取消并等待启动、运行及清理完成。
// 调用者须先提交父级生命周期；释放临时闸后，持久归档或删除事实继续拒绝晚到执行。
func (m *Manager) StopConversationSidecars(ctx context.Context, workspace, conversation string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := key(workspace, conversation)
	m.mu.Lock()
	if m.stoppingSidecars == nil {
		m.stoppingSidecars = map[string]int{}
	}
	m.stoppingSidecars[id]++
	var attempts []*sidecarAttempt
	for a := range m.sidecarAttempts {
		if a.scope == id {
			a.cancel()
			attempts = append(attempts, a)
		}
	}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.stoppingSidecars[id]--
		if m.stoppingSidecars[id] == 0 {
			delete(m.stoppingSidecars, id)
		}
	}()
	var result error
	for _, a := range attempts {
		select {
		case <-a.done:
			result = errors.Join(result, a.err)
		case <-ctx.Done():
			return errors.Join(result, ctx.Err())
		}
	}
	return errors.Join(result, m.purgeSidecarRoots(ctx, workspace, conversation))
}
