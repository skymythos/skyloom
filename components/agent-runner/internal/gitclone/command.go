// Package gitclone 为仓库准备提供服从父取消和总期限的 Git 进程执行边界。
package gitclone

import (
	"context"
	"errors"
	"io"
	"os/exec"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
)

// Run 执行尚未启动的 CommandContext；总期限和取消由调用方 context 控制。
// Git 没有日志输出不代表失活；取消时终止整个进程组并保留期限原因。
func Run(ctx context.Context, command *exec.Cmd, stdout, stderr io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	processgroup.ConfigureCancellation(command)
	command.Stdout, command.Stderr = stdout, stderr
	err := command.Run()
	if ctx.Err() != nil {
		return errors.Join(ctx.Err(), err)
	}
	return err
}
