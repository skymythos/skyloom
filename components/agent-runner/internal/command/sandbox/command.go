package sandbox

import (
	"errors"
	"os"
	"strconv"

	development "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/bootstrap/development"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sandboxsecrets"
	projectworkdir "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"

	"github.com/spf13/cobra"
)

// NewCommand 构造开发环境入口；帮助与参数校验不会启动运行时。
func NewCommand() *cobra.Command {
	command := &cobra.Command{
		Use: "sandbox", Aliases: []string{"development-environment"},
		Short: "启动持久开发环境", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if err := sandboxsecrets.ScrubAndLoad(); err != nil {
				return err
			}
			if groupSandboxEnvironment(os.LookupEnv) {
				return development.RunGroup(command.Context())
			}
			return development.Run(command.Context())
		},
	}
	command.AddCommand(NewCloneProxyCommand(), newWorkspaceSourceInitCommand())
	return command
}

// groupSandboxEnvironment 对部分配置也选择群入口，由群启动校验失败，避免降级个人宿主。
func groupSandboxEnvironment(lookup func(string) (string, bool)) bool {
	_, group := lookup("FUSION_GROUP_SANDBOX_ID")
	_, environment := lookup("FUSION_GROUP_SANDBOX_ENVIRONMENT_ID")
	return group || environment
}

// NewCloneProxyCommand 保留 SSH ProxyCommand 对同一二进制的隐藏自调用入口。
func NewCloneProxyCommand() *cobra.Command {
	return &cobra.Command{
		Use: "git-proxy-connect host port", Hidden: true, Args: cobra.ExactArgs(2),
		RunE: func(command *cobra.Command, args []string) error {
			port, err := strconv.Atoi(args[1])
			if err != nil || port < 1 || port > 65535 {
				return errors.New("invalid proxy port")
			}
			if err := projectworkdir.RunCloneProxyConnect(command.Context(), args[0], port); err != nil {
				// 代理 URL 含短期凭据，CLI 只暴露固定错误。
				return errors.New("clone proxy connection failed")
			}
			return nil
		},
	}
}
