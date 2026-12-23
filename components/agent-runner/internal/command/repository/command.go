// Package repository 提供固定的 Sandbox 仓库准备入口。
package repository

import (
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/gitclone"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	"github.com/spf13/cobra"
	"os"
	"os/signal"
	"syscall"
)

// NewCommand 只在执行时读取预算，--help 不读取存储或启动 Git。
func NewCommand() *cobra.Command {
	options := gitclone.Options{}
	var total string
	command := &cobra.Command{
		Use: "repository-prepare", Short: "Prepare a frozen repository with bounded Git execution", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			totalValue := total
			if totalValue == "" {
				totalValue = os.Getenv(clonebudget.TimeoutEnvironment)
			}
			budget, err := clonebudget.ParseBudget(totalValue)
			if err != nil {
				return err
			}
			options.Budget = budget
			options.Output = command.OutOrStdout()
			ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return gitclone.Prepare(ctx, options)
		},
	}
	flags := command.Flags()
	flags.StringVar(&options.Directory, "directory", "/workspace/repository", "absolute empty checkout directory")
	flags.StringVar(&options.URL, "url", "", "repository URL without credentials")
	flags.StringVar(&options.Branch, "branch", "", "branch to check out")
	flags.StringVar(&options.Revision, "revision", "", "optional frozen commit SHA")
	flags.StringVar(&total, "timeout", "", "total Git preparation budget (default 15m or FUSION_GIT_CLONE_TIMEOUT)")
	return command
}
