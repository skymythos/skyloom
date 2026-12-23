// Package agentruntime 集中原生 Harness 的定义与无进程接入规则，供控制面和 Runner 共用。
package agentruntime

import (
	"os"
	"slices"
	"sort"
	"strings"
)

const OptionalRuntimesEnv = "FUSION_OPTIONAL_AGENT_RUNTIMES"

var definitions = []Definition{
	{Descriptor: Descriptor{
		RuntimeID: "codex", DisplayName: "Codex CLI", AdapterPackage: "@agentclientprotocol/codex-acp",
		AdapterVersion: PackageVersion("@agentclientprotocol/codex-acp"), ACPProtocolVersion: 1, AgentName: "Codex CLI", AgentVersion: PackageVersion("@openai/codex"),
		ModelProtocols: []string{ProtocolOpenAIResponses},
		WorkModes:      []WorkMode{{ID: "default", Name: "执行"}, {ID: "plan", Name: "规划"}},
	}, Label: "Codex", Home: ".codex", HomeEnv: "CODEX_HOME", InstructionFile: "AGENTS.md", Command: "codex-acp", NativeCommand: "codex", CommandEnv: "FUSION_CODEX_ACP_COMMAND", NativeEnv: "FUSION_CODEX_COMMAND", NeedsTokenCapacities: false, LocalCLI: true, ExactModelSelection: false, Bundled: true},
	{Descriptor: Descriptor{
		RuntimeID: "claude", DisplayName: "Claude Code", AdapterPackage: "@agentclientprotocol/claude-agent-acp",
		AdapterVersion: PackageVersion("@agentclientprotocol/claude-agent-acp"), ACPProtocolVersion: 1, AgentName: "Claude Agent SDK", AgentVersion: PackageVersion("@anthropic-ai/claude-agent-sdk"),
		ModelProtocols: []string{ProtocolAnthropicMessages},
		WorkModes:      []WorkMode{{ID: "default", Name: "执行"}, {ID: "plan", Name: "规划"}},
	}, Label: "Claude Code", Home: ".claude", HomeEnv: "CLAUDE_CONFIG_DIR", InstructionFile: "CLAUDE.md", Command: "claude-agent-acp", NativeCommand: "claude", CommandEnv: "FUSION_CLAUDE_ACP_COMMAND", NativeEnv: "FUSION_CLAUDE_COMMAND", NeedsTokenCapacities: false, LocalCLI: true, ExactModelSelection: false, Bundled: false},
	{Descriptor: Descriptor{
		RuntimeID: "pi", DisplayName: "Pi", AdapterPackage: "@fusion/pi-acp",
		AdapterVersion: PackageVersion("@fusion/pi-acp"), ACPProtocolVersion: 1, AgentName: "Pi", AgentVersion: PackageVersion("@earendil-works/pi-coding-agent"),
		ModelProtocols: []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions},
		WorkModes:      []WorkMode{{ID: "default", Name: "执行"}, {ID: "plan", Name: "规划"}},
	}, Label: "Pi", Home: ".pi/agent", HomeEnv: "PI_CODING_AGENT_DIR", InstructionFile: "AGENTS.md", Command: "fusion-pi-acp", NativeCommand: "pi", CommandEnv: "FUSION_PI_ACP_COMMAND", NativeEnv: "FUSION_PI_COMMAND", NeedsTokenCapacities: true, LocalCLI: true, ExactModelSelection: false, Bundled: true},
	{Descriptor: Descriptor{
		RuntimeID: "deepseek", DisplayName: "DeepSeek Harness", AdapterPackage: "@deepseek-ai/dsh-acp",
		AdapterVersion: PackageVersion("@deepseek-ai/dsh-acp"), ACPProtocolVersion: 1, AgentName: "DeepSeek Harness", AgentVersion: PackageVersion("@deepseek-ai/dsh"),
		ModelProtocols: []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions},
		WorkModes:      []WorkMode{{ID: "default", Name: "执行"}},
	}, Label: "DeepSeek Harness", Home: ".dsh", HomeEnv: "DSH_HOME", InstructionFile: "AGENTS.md", Command: "dsh", NativeCommand: "dsh", CommandEnv: "FUSION_DEEPSEEK_COMMAND", NativeEnv: "FUSION_DEEPSEEK_COMMAND", NeedsTokenCapacities: true, LocalCLI: false, ExactModelSelection: true, Arguments: []string{"--profile", "acp"}, Bundled: true},
	{Descriptor: Descriptor{
		RuntimeID: "qwen", DisplayName: "Qwen Code", AdapterPackage: "@qwen-code/qwen-code",
		AdapterVersion: PackageVersion("@qwen-code/qwen-code"), ACPProtocolVersion: 1, AgentName: "Qwen Code", AgentVersion: PackageVersion("@qwen-code/qwen-code"),
		ModelProtocols: []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions},
		WorkModes:      []WorkMode{{ID: "default", Name: "执行"}, {ID: "plan", Name: "规划"}},
	}, Label: "Qwen Code", Home: ".qwen", HomeEnv: "QWEN_HOME", InstructionFile: "AGENTS.md", Command: "qwen", NativeCommand: "qwen", CommandEnv: "FUSION_QWEN_COMMAND", NativeEnv: "FUSION_QWEN_COMMAND", NeedsTokenCapacities: false, LocalCLI: false, ExactModelSelection: true, Arguments: []string{"--acp"}, Bundled: false},
}

func IsEnabled(runtimeID string) bool {
	definition, ok := Get(runtimeID)
	if !ok {
		return false
	}
	if definition.Bundled {
		return true
	}
	raw := strings.TrimSpace(os.Getenv(OptionalRuntimesEnv))
	if raw == "" {
		return false
	}
	for token := range strings.SplitSeq(raw, ",") {
		normalized := strings.ToLower(strings.TrimSpace(token))
		if normalized == "all" || normalized == "*" || normalized == definition.RuntimeID {
			return true
		}
	}
	return false
}

// Catalog 返回已启用的 Harness 目录（默认仅包含公开镜像内置的 pi、codex、deepseek）。
func Catalog() []Descriptor {
	result := make([]Descriptor, 0, len(definitions))
	for _, definition := range definitions {
		if !IsEnabled(definition.RuntimeID) {
			continue
		}
		descriptor := definition.Descriptor
		descriptor.ModelProtocols = append([]string(nil), descriptor.ModelProtocols...)
		descriptor.WorkModes = append([]WorkMode(nil), descriptor.WorkModes...)
		result = append(result, descriptor)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].RuntimeID < result[j].RuntimeID })
	return result
}

// Lookup 返回 Harness 定义的独立副本；未知 ID 不回退到其他 Harness。
func Lookup(runtimeID string) (Descriptor, bool) {
	definition, ok := Get(runtimeID)
	return definition.Descriptor, ok
}

// Get 返回唯一注册定义，切片复制防止调用方改变其他执行的默认行为。
func Get(runtimeID string) (Definition, bool) {
	for _, definition := range definitions {
		if definition.RuntimeID != strings.TrimSpace(runtimeID) {
			continue
		}
		definition.ModelProtocols = append([]string(nil), definition.ModelProtocols...)
		definition.WorkModes = append([]WorkMode(nil), definition.WorkModes...)
		definition.Arguments = append([]string(nil), definition.Arguments...)
		return definition, true
	}
	return Definition{}, false
}

// Supports 判断注册的模型协议边界，不推测上游能力。
func Supports[P ~string](runtimeID string, protocol P) bool {
	descriptor, exists := Lookup(runtimeID)
	if !exists {
		return false
	}
	return slices.Contains(descriptor.ModelProtocols, string(protocol))
}

// Default 在已启用的 Harness 中按稳定优先顺序选择默认执行器。
func Default[P ~string](protocol P) (Descriptor, bool) {
	for _, runtimeID := range []string{"claude", "codex", "pi"} {
		if IsEnabled(runtimeID) && Supports(runtimeID, protocol) {
			return Lookup(runtimeID)
		}
	}
	return Descriptor{}, false
}
