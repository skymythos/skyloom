package agentsession

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func configureSubscriptionCommand(cmd *exec.Cmd, c *conversation, workDir string, in agentbotv1.RunRequest) error {
	if err := in.Model.ValidateSubscription(in.RuntimeID); err != nil {
		return err
	}
	info, err := os.Lstat(workDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("native subscription working directory unavailable")
	}
	workspace := c.WorkingDirectory
	// Qwen 按逗号拆分该选项，并裁掉每段的首尾空白。
	if !filepath.IsAbs(workspace) || strings.Contains(workspace, ",") || strings.TrimSpace(workspace) != workspace {
		return errors.New("native subscription requires a single absolute workspace path")
	}
	// Runner 配置决定可执行文件，模型和工作目录只作为选项值传入。
	cmd.Args = append(cmd.Args, "--model="+in.Model.ModelID, "--include-directories="+workspace)
	// 原生进程从会话 HOME 启动，ACP 则使用受信任的目录，避免客户端加载项目的 .env。
	cmd.Dir = c.Home
	cmd.Stderr = io.Discard
	return nil
}

// subscriptionProcessEnvironment 仅传入官方账号配置和最少的宿主环境，以隔离 Gateway 与 API 凭据。
func (m *Manager) subscriptionProcessEnvironment(home string, profile []string, gitCredentials []agentbotv1.GitCredential) []string {
	env := []string{
		"HOME=" + home, "NO_BROWSER=1",
		"QWEN_CODE_SYSTEM_SETTINGS_PATH=/etc/fusion/qwen-sandbox-settings.json",
		"QWEN_CODE_TRUSTED_FOLDERS_PATH=/etc/fusion/qwen-sandbox-trusted-folders.json",
	}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "PATH", "LANG", "LC_ALL", "TZ", "TMPDIR":
			env = append(env, entry)
		}
	}
	return m.appendGitEnvironment(append(env, profile...), gitCredentials)
}
