// Package processgroup 为普通开发机进程提供同组取消，不依赖 namespace 隔离。
package processgroup

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// ConfigureCancellation 为尚未启动的 CommandContext 配置独立进程组。
// 调用者须使用默认 Cancel、Pgid=0 且未启用 Setsid；其余 SysProcAttr 保留。
// context 取消会终止同组后代并限制管道收尾时间；Start/Wait 仍由调用者唯一拥有。
func ConfigureCancellation(command *exec.Cmd) {
	attributes := syscall.SysProcAttr{}
	if command.SysProcAttr != nil {
		attributes = *command.SysProcAttr
	}
	attributes.Setpgid = true
	command.SysProcAttr = &attributes
	command.WaitDelay = 2 * time.Second
	command.Cancel = func() error {
		if command.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
