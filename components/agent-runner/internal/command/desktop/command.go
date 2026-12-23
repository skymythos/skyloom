// Package desktop 提供 fusion-harness desktop 命令：按需前台运行 noVNC 桌面视图。
package desktop

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/desktop"
	"github.com/spf13/cobra"
)

const (
	// 默认值与被有头浏览器启动的 Xvfb（:99）以及约定的 noVNC 端口一致。
	defaultDisplay = ":99"
	defaultPort    = 6080
	defaultVNCPort = 5900
)

// NewCommand 构造 desktop 命令树；帮助与参数校验不会探测 X display 或启动子进程。
func NewCommand() *cobra.Command { return newCommand(desktop.Serve) }

// newCommand 允许测试注入执行函数：命令适配层只负责参数、信号与 I/O，领域行为在 desktop 包。
func newCommand(serve func(context.Context, desktop.Options) error) *cobra.Command {
	var options serveOptions
	root := &cobra.Command{Use: "desktop", Short: "按需查看 Sandbox 有头浏览器桌面"}
	serveCommand := &cobra.Command{
		Use:   "serve",
		Short: "前台启动 x11vnc 与 noVNC 按需视图",
		Long: "在已运行的有头浏览器 Xvfb 上启动 x11vnc 与 websockify，输出 FUSION_DESKTOP_READY，" +
			"随后通过 http://127.0.0.1:<port>/vnc.html 访问。",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			// SIGINT/SIGTERM 转为上下文取消，由 desktop.Serve 回收整个视图进程组。
			ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return serve(ctx, desktop.Options{
				Display: options.display,
				Port:    options.port,
				VNCPort: options.vncPort,
				Stdout:  command.OutOrStdout(),
				Stderr:  command.ErrOrStderr(),
			})
		},
	}
	serveCommand.Flags().StringVar(&options.display, "display", defaultDisplay, "有头浏览器使用的 X display（如 :99）")
	serveCommand.Flags().IntVar(&options.port, "port", defaultPort, "noVNC HTTP 端口")
	serveCommand.Flags().IntVar(&options.vncPort, "vnc-port", defaultVNCPort, "loopback VNC 端口")
	root.AddCommand(serveCommand)
	return root
}

type serveOptions struct {
	display string
	port    int
	vncPort int
}
