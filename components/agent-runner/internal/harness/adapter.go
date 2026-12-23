package harness

import (
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// Adapter 绑定同一镜像中的接入定义和组合根确认的命令，不持有业务状态。
type Adapter struct {
	RuntimeID string
	Version   string
	Command   []string
}

// Adapters 只登记显式启用的命令；协议参数由组合根从同一定义生成。
func Adapters(commands map[string][]string) map[string]Adapter {
	result := make(map[string]Adapter, len(commands))
	for runtimeID, command := range commands {
		definition, ok := agentruntime.Get(runtimeID)
		if !ok || len(command) == 0 {
			continue
		}
		result[runtimeID] = Adapter{RuntimeID: runtimeID, Version: definition.AdapterVersion, Command: append([]string(nil), command...)}
	}
	return result
}

// ValidateInstallation 保留 Task 既有的必需命令检查；其他 Harness 按冻结选择验证。
func ValidateInstallation(commands map[string][]string, nativeCommands map[string]string, bridge string) error {
	for _, runtimeID := range []string{"codex", "claude"} {
		command := commands[runtimeID]
		if len(command) == 0 || strings.TrimSpace(command[0]) == "" || strings.TrimSpace(nativeCommands[runtimeID]) == "" {
			return errors.New("preinstalled ACP adapters, native Agent executables and Agent bridge command are required")
		}
	}
	if strings.TrimSpace(bridge) == "" {
		return errors.New("preinstalled ACP adapters, native Agent executables and Agent bridge command are required")
	}
	return nil
}
