package acpbot

import (
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// SupportsReadOnlyDiagnostic 由原生驱动声明诊断所需的权限与协议组合，业务层不持有 CLI 分支。
// 协议兼容本身不代表具备诊断所需的原生只读策略。
func (d *Driver) SupportsReadOnlyDiagnostic(runtimeID, protocol string, command []string, nativeCommand string) bool {
	if !diagnosticCommandAllowed(runtimeID, command, nativeCommand) {
		return false
	}
	switch runtimeID {
	case "codex":
		return protocol == agentruntime.ProtocolOpenAIResponses
	case "claude":
		return protocol == agentruntime.ProtocolAnthropicMessages
	default:
		return false
	}
}

// diagnosticCommandAllowed 仅接受目录声明的固定协议参数；任意附加启动配置都可能覆盖会话只读模式。
// 原生命令覆盖只允许一个可执行文件，不能把 bypass/dangerous 等参数藏在字符串中。
func diagnosticCommandAllowed(runtimeID string, command []string, nativeCommand string) bool {
	definition, exists := agentruntime.Get(runtimeID)
	if !exists || len(command) == 0 {
		return false
	}
	if !diagnosticExecutable(command[0]) || !slices.Equal(command[1:], definition.Arguments) {
		return false
	}
	return nativeCommand == "" || diagnosticExecutable(nativeCommand)
}

func diagnosticExecutable(command string) bool {
	return command != "" && !strings.HasPrefix(command, "-") && !strings.ContainsAny(command, " \t\r\n")
}
