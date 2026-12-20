package ide

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

type CodeServerLauncher struct {
	Command         string
	ExtraArgs       []string
	StartupTimeout  time.Duration
	ProcessRegistry interface{ RegisterManagedRoot(pid int) func() }
}

func (l CodeServerLauncher) Launch(ctx context.Context, binding runnerv1.SessionBinding, config LaunchConfig) (Process, error) {
	command := strings.TrimSpace(l.Command)
	if command == "" {
		command = "code-server"
	}
	if l.StartupTimeout <= 0 {
		l.StartupTimeout = 20 * time.Second
	}
	_ = os.Remove(config.SocketPath)
	arguments := []string{"--socket", config.SocketPath, "--socket-mode", "0660", "--auth", "none", "--disable-telemetry", "--disable-update-check", "--user-data-dir", config.UserDataDir, "--extensions-dir", config.ExtensionsDir, "--idle-timeout-seconds", "0"}
	arguments = append(arguments, l.ExtraArgs...)
	arguments = append(arguments, binding.WorkDir)
	childContext, cancel := context.WithCancel(ctx)
	child := exec.CommandContext(childContext, command, arguments...)
	// code-server 的 Node 子进程持有 socket；取消时必须停止整个进程组。
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	child.Cancel = func() error { return syscall.Kill(-child.Process.Pid, syscall.SIGKILL) }
	child.Dir = binding.WorkDir
	child.Env = append(os.Environ(), config.Environment...)
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start code-server: %w", err)
	}
	var unregister func()
	if l.ProcessRegistry != nil && child.Process != nil {
		unregister = l.ProcessRegistry.RegisterManagedRoot(child.Process.Pid)
	}
	process := &codeServerProcess{command: child, cancel: cancel, done: make(chan error, 1), socketPath: config.SocketPath}
	go safego.Run("ide.code_server_wait", func() {
		err := child.Wait()
		if unregister != nil {
			unregister()
		}
		process.done <- err
		close(process.done)
	})
	return waitCodeServerSocket(ctx, config.SocketPath, l.StartupTimeout, process)
}

func waitCodeServerSocket(ctx context.Context, socketPath string, timeout time.Duration, process *codeServerProcess) (*codeServerProcess, error) {
	deadline := time.Now().Add(timeout)
	timer := time.NewTimer(25 * time.Millisecond)
	defer timer.Stop()
	for {
		connection, err := net.DialTimeout("unix", socketPath, 100*time.Millisecond)
		if err == nil {
			_ = connection.Close()
			return process, nil
		}
		if time.Now().After(deadline) {
			_ = process.Stop()
			return nil, errors.New("code-server did not open its Unix socket before the startup deadline")
		}
		timer.Reset(25 * time.Millisecond)
		select {
		case result := <-process.done:
			return nil, fmt.Errorf("code-server exited during startup: %w", result)
		case <-timer.C:
		case <-ctx.Done():
			_ = process.Stop()
			return nil, ctx.Err()
		}
	}
}

type codeServerProcess struct {
	command    *exec.Cmd
	cancel     context.CancelFunc
	done       chan error
	socketPath string
	once       sync.Once
}

func (p *codeServerProcess) Transport() http.RoundTripper {
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", p.socketPath)
	}}
}

func (p *codeServerProcess) Stop() error {
	p.once.Do(func() {
		p.cancel()
		// 等待父进程退出，避免空闲回收与下一次启动交错使用同一 socket。
		<-p.done
	})
	return nil
}

func (p *codeServerProcess) Done() <-chan error { return p.done }
