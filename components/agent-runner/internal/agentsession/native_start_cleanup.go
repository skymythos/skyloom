package agentsession

import (
	"context"
	"os/exec"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// startNativeCommand 在协议初始化前登记真实进程，直到加入 live 或确认 Wait 退出才撤销。
// 永久删除接管初始化中的进程；取消登记之前已封禁的迟到启动也必须立即 kill。
func (m *Manager) startNativeCommand(native *runtime, command *exec.Cmd) error {
	native.command = command
	if err := command.Start(); err != nil {
		return err
	}
	unregister := m.registerManagedRoot(command)
	m.mu.Lock()
	if m.startingRuntimes == nil {
		m.startingRuntimes = map[*runtime]struct{}{}
	}
	m.startingRuntimes[native] = struct{}{}
	blocked := m.closed || m.quiescingConversations[key(native.workspaceID, native.conversationID)]
	m.mu.Unlock()
	go safego.Run("agentsession.start_native_command", func() {
		_ = command.Wait()
		unregister()
		close(native.exited)
		m.mu.Lock()
		delete(m.startingRuntimes, native)
		m.mu.Unlock()
	})
	if blocked {
		killProcessGroup(command)
		return processes.ErrBusy
	}
	return nil
}

func (m *Manager) registerManagedRoot(command *exec.Cmd) func() {
	if command == nil || command.Process == nil {
		return func() {}
	}
	registrar, ok := m.cfg.Activity.(interface{ RegisterManagedRoot(int) func() })
	if !ok {
		return func() {}
	}
	return registrar.RegisterManagedRoot(command.Process.Pid)
}

// stopFailedNative 在启动失败后先 kill 并确认退出，再允许 Run lease 结束。
// 已取消的 Run 仍有独立清理预算；未能证明退出的句柄留在 startingRuntimes 供后续清理。
func (m *Manager) stopFailedNative(ctx context.Context, native *runtime) error {
	if native.command == nil || native.command.Process == nil {
		return nil
	}
	killProcessGroup(native.command)
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	select {
	case <-native.exited:
		return nil
	case <-cleanup.Done():
		return cleanup.Err()
	}
}
