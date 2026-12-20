package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentbridge"
)

func runClaudeOwner(ctx context.Context, socket string, arguments []string, input io.Reader, output, errorOutput io.Writer) (int, error) {
	if slices.Equal(arguments, []string{"auth", "status", "--json"}) {
		return runClaudeAuthStatus(ctx, input, output, errorOutput)
	}
	cwd, _ := os.Getwd()
	return agentbridge.BridgeClaudeStream(ctx, socket, "owner", "", cwd, arguments, input, output, errorOutput)
}

// ACP 的后台身份探测不属于 Agent 会话，不能占用唯一的 owner 连接。
// 只直通这条只读命令；正式 SDK 会话仍由 Runner 启动并执行权限策略。
func runClaudeAuthStatus(ctx context.Context, input io.Reader, output, errorOutput io.Writer) (int, error) {
	// 使用 Sandbox 安装合同中的固定 CLI，不能让会话参数选择其他程序。
	command := exec.CommandContext(ctx, "claude", "auth", "status", "--json")
	command.Stdin, command.Stdout, command.Stderr = input, output, errorOutput
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() >= 0 {
			return exit.ExitCode(), nil
		}
		return 1, fmt.Errorf("run native Claude auth status: %w", err)
	}
	return 0, nil
}
