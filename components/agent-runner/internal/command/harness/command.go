package harness

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/browser"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/desktop"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/render"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/repository"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/command/sandbox"
	"github.com/spf13/cobra"
)

// NewCommand 每次构造独立命令树，帮助与校验不读取业务存储。
func NewCommand() *cobra.Command {
	root := &cobra.Command{Use: "fusion-harness", Short: "Fusion Agent Runner", SilenceUsage: true, SilenceErrors: true}
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(browser.NewCommand(), desktop.NewCommand(), sandbox.NewCommand(), render.NewCommand(), repository.NewCommand(), sandbox.NewCloneProxyCommand())
	return root
}

// Execute 将历史二进制名映射到固定子命令，不改写进程全局 argv。
func Execute(executable string, args []string) error {
	root := NewCommand()
	root.SetArgs(commandArguments(executable, args))
	started := false
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		started = true
		if cmd.Name() == "sandbox" {
			return GuardCloudNoSQLite(os.LookupEnv, "conversations.sqlite")
		}
		return nil
	}
	if err := root.Execute(); err != nil {
		if !started {
			return invocationError{err}
		}
		return err
	}
	return nil
}

func commandArguments(executable string, args []string) []string {
	switch filepath.Base(executable) {
	case "fusion-development-environment":
		return append([]string{"sandbox"}, args...)
	default:
		return args
	}
}

type invocationError struct{ error }

func (invocationError) ExitCode() int { return 2 }

// ExitCode 保留配置/参数错误的退出码，其他执行错误返回 1。
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var coded interface{ ExitCode() int }
	if errors.As(err, &coded) {
		return coded.ExitCode()
	}
	return 1
}
