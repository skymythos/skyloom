package agentruntime

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// DefaultTaskRuntimeID 保留未指定 WorkNode runtime 时的既有默认值。
const DefaultTaskRuntimeID = "pi"

// Definition 是一个 Harness 的无状态接入定义；不持有账号、凭据或会话状态。
// Get("deepseek") 返回其隔离目录与 ACP 启动参数，未知 ID 返回 false。
type Definition struct {
	Descriptor
	Label                string
	Home                 string
	HomeEnv              string
	InstructionFile      string
	Command              string
	Arguments            []string
	NativeCommand        string
	CommandEnv           string
	NativeEnv            string
	NeedsTokenCapacities bool
	LocalCLI             bool
	ExactModelSelection  bool
	Bundled              bool
}

// All 返回注册顺序中的独立定义，用于物化原生目录；展示排序仍由 Catalog 决定。
func All() []Definition {
	result := make([]Definition, 0, len(definitions))
	for _, definition := range definitions {
		copy, _ := Get(definition.RuntimeID)
		result = append(result, copy)
	}
	return result
}

// NativeHome 返回当前执行 HOME 下的原生目录，不创建目录或解析符号链接。
func (d Definition) NativeHome(home string) string { return filepath.Join(home, d.Home) }

// CommandLine 只替换可执行文件，保留该 Harness 必需的固定协议参数。
func (d Definition) CommandLine(command string) []string {
	if strings.TrimSpace(command) == "" {
		command = d.Command
	}
	return append([]string{command}, d.Arguments...)
}

// Commands 在组合根读取既有覆盖变量；返回值由当前进程持有，不修改注册定义。
func Commands() map[string][]string {
	result := make(map[string][]string, len(definitions))
	for _, definition := range definitions {
		result[definition.RuntimeID] = definition.CommandLine(os.Getenv(definition.CommandEnv))
	}
	return result
}

// NativeCommands 只在组合根读取原生命令覆盖，执行路径不重复读取进程环境。
func NativeCommands() map[string]string {
	result := make(map[string]string, len(definitions))
	for _, definition := range definitions {
		command := os.Getenv(definition.NativeEnv)
		if strings.TrimSpace(command) == "" {
			command = definition.NativeCommand
		}
		result[definition.RuntimeID] = command
	}
	return result
}

// CommandOverride 将已确认的命令映射为协议 argv；空值保留“未启用”语义。
func CommandOverride(runtimeID, command string) []string {
	definition, ok := Get(runtimeID)
	if !ok || strings.TrimSpace(command) == "" {
		return nil
	}
	return definition.CommandLine(command)
}

// SupportsWorkMode 只返回平台已接入的模式，原生新增模式不会自动获得授权。
func SupportsWorkMode(runtimeID, mode string) bool {
	definition, _ := Get(runtimeID)
	for _, candidate := range definition.WorkModes {
		if candidate.ID == mode {
			return true
		}
	}
	return false
}

// HomeEnvironment 保持既有共用 HOME 变量；DSH 与 Qwen 只在被选中时单独注入。
func HomeEnvironment(home string) []string {
	result := []string{"HOME=" + home}
	for _, definition := range definitions {
		if definition.RuntimeID != "deepseek" && definition.RuntimeID != "qwen" {
			result = append(result, definition.HomeEnv+"="+definition.NativeHome(home))
		}
	}
	return result
}

// NativeDirectories 按父目录在前的顺序返回原生目录，调用方仍逐级拒绝符号链接。
func NativeDirectories() []string {
	var result []string
	for _, definition := range definitions {
		current := ""
		for part := range strings.SplitSeq(filepath.FromSlash(definition.Home), string(filepath.Separator)) {
			current = filepath.Join(current, part)
			if !slices.Contains(result, current) {
				result = append(result, current)
			}
		}
	}
	return result
}

// ModelCandidate 保留旧目录无协议能力快照时的 Pi 候选语义；执行时仍严格验证容量。
func ModelCandidate(runtimeID string, capacitiesKnown, protocolsDeclared bool) bool {
	return !RequiresTokenCapacities(runtimeID) || capacitiesKnown || runtimeID == "pi" && !protocolsDeclared
}

// PreferredTaskRuntime 保持显式协议能力下 Pi 优先、旧目录沿用原有排序的规则。
func PreferredTaskRuntime(available []string, protocolsDeclared bool) string {
	if protocolsDeclared && slices.Contains(available, DefaultTaskRuntimeID) {
		return DefaultTaskRuntimeID
	}
	if len(available) == 0 {
		return ""
	}
	return available[0]
}

// RequiresTokenCapacities 集中原生目录对模型容量的前置要求。
func RequiresTokenCapacities(runtimeID string) bool {
	definition, ok := Get(runtimeID)
	return ok && definition.NeedsTokenCapacities
}
