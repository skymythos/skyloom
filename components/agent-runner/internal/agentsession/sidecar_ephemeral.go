package agentsession

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

func (m *Manager) prepareEphemeralDirectories(input agentbotv1.SidecarRunRequest, directory string) (root, home, cwd string, err error) {
	root, err = m.createSidecarRoot(input)
	if err != nil {
		return "", "", "", err
	}
	// 只清理由本次调用新建的目录；不能删除发生碰撞的其他临时会话。
	cleanupRoot := root
	defer func() {
		if err != nil {
			_ = m.removeSidecarRoot(cleanupRoot)
		}
	}()
	if err = os.WriteFile(filepath.Join(root, sidecarMarker), []byte(strconv.Itoa(os.Getpid())+"\n"), 0600); err != nil {
		return "", "", "", err
	}
	if err = writeSidecarScope(root, input); err != nil {
		return "", "", "", err
	}
	home, cwd = filepath.Join(root, "home"), directory
	if err = os.Mkdir(home, 0700); err != nil {
		return "", "", "", err
	}
	if cwd == "" {
		cwd = filepath.Join(root, "cwd")
		if err = os.Mkdir(cwd, 0700); err != nil {
			return "", "", "", err
		}
	}
	if err = prepareNativeConfigDirectories(home); err != nil {
		return "", "", "", err
	}
	return root, home, cwd, nil
}

func (m *Manager) startEphemeralProcess(ctx context.Context, rt *runtime, reserved *bool) func(*exec.Cmd) error {
	return func(command *exec.Cmd) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		rt.command = command
		if err := command.Start(); err != nil {
			return err
		}
		unregister := m.registerManagedRoot(command)
		go safego.Run("agentsession.ephemeral_wait", func() {
			_ = command.Wait()
			unregister()
			close(rt.exited)
		})
		m.mu.Lock()
		m.sidecarStarting--
		*reserved = false
		if m.closed {
			m.mu.Unlock()
			killProcessGroup(command)
			<-rt.exited
			return errors.New("agent session manager is closed")
		}
		m.sidecars[command] = struct{}{}
		m.mu.Unlock()
		return nil
	}
}

func (m *Manager) stopEphemeralStartup(rt *runtime) {
	killProcessGroup(rt.command)
	if rt.command != nil && rt.command.Process != nil {
		<-rt.exited
	}
	m.releaseSidecar(rt.command)
}
