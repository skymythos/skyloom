package desktop

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
)

// SetViewOnly 在 VNC 服务端同步切换所有新旧连接的输入权限，不依赖客户端 URL。
// display 必须是本地显示；失败交由调用方处理，不能把仅更新前端标志当作已切换。
func SetViewOnly(ctx context.Context, display string, enabled bool) error {
	if _, err := DisplaySocket(display, defaultX11SocketDir); err != nil {
		return err
	}
	command := exec.CommandContext(ctx, defaultX11VNC, "-sync", "-R", "noviewonly")
	if enabled {
		command = exec.CommandContext(ctx, defaultX11VNC, "-sync", "-R", "viewonly")
	}
	command.Env = append(os.Environ(), "DISPLAY="+display)
	processgroup.ConfigureCancellation(command)
	return command.Run()
}

// SetTigerVNCViewOnly 通过 vncconfig 同步切换 Xtigervnc 的输入与改分辨率权限，
// 并显式检查输出中的 failed 文本（TigerVNC 拒绝修改参数时仍可能返回退出码 0）。
func SetTigerVNCViewOnly(ctx context.Context, display string, enabled bool) error {
	if _, err := DisplaySocket(display, defaultX11SocketDir); err != nil {
		return err
	}
	for _, command := range tigerVNCCommands(ctx, enabled) {
		command.Env = append(os.Environ(), "DISPLAY="+display)
		processgroup.ConfigureCancellation(command)
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("desktop: 执行 %v 失败: %w", command.Args, err)
		}
		if strings.Contains(strings.ToLower(string(output)), "failed") {
			return fmt.Errorf("desktop: 执行 %v 被拒绝: %s", command.Args, strings.TrimSpace(string(output)))
		}
	}
	return nil
}

func tigerVNCCommands(ctx context.Context, enabled bool) []*exec.Cmd {
	if enabled {
		return []*exec.Cmd{
			exec.CommandContext(ctx, defaultVNCConfig, "-set", "AcceptPointerEvents=0"),
			exec.CommandContext(ctx, defaultVNCConfig, "-set", "AcceptKeyEvents=0"),
			exec.CommandContext(ctx, defaultVNCConfig, "-set", "AcceptCutText=0"),
			exec.CommandContext(ctx, defaultVNCConfig, "-set", "AcceptSetDesktopSize=0"),
		}
	}
	return []*exec.Cmd{
		exec.CommandContext(ctx, defaultVNCConfig, "-set", "AcceptPointerEvents=1"),
		exec.CommandContext(ctx, defaultVNCConfig, "-set", "AcceptKeyEvents=1"),
		exec.CommandContext(ctx, defaultVNCConfig, "-set", "AcceptCutText=1"),
		exec.CommandContext(ctx, defaultVNCConfig, "-set", "AcceptSetDesktopSize=1"),
	}
}
