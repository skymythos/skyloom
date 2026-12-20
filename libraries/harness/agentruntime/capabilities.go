package agentruntime

import "strings"

// SupportsPersonalSubscription reports whether runtimeID may execute personal subscription tasks.
func SupportsPersonalSubscription(runtimeID string) bool {
	switch strings.TrimSpace(runtimeID) {
	case "pi", "codex":
		return true
	default:
		return false
	}
}

// SupportsPersonalChat reports whether runtimeID supports interactive personal-subscription chat turns.
func SupportsPersonalChat(runtimeID string) bool {
	return strings.TrimSpace(runtimeID) == "pi"
}

// SupportsActiveTurnInput reports whether runtimeID accepts steering input during an active conversation turn.
func SupportsActiveTurnInput(runtimeID string) bool {
	return strings.TrimSpace(runtimeID) == "pi"
}

// UsesPrefixedMCPToolNames reports whether runtimeID exposes MCP tools under
// mcp_<server>_<tool>__v1 names that should be spelled out in prompts.
func UsesPrefixedMCPToolNames(runtimeID string) bool {
	return strings.TrimSpace(runtimeID) == "pi"
}

// SupportsCrossProtocolHandoff 判断 runtimeID 是否支持在同一原生会话内跨模型协议切换并恢复上下文。
func SupportsCrossProtocolHandoff(runtimeID string) bool {
	switch strings.TrimSpace(runtimeID) {
	case "pi", "deepseek", "qwen":
		return true
	default:
		return false
	}
}

// SupportsSkillsOverMCP 判断 runtimeID 的上游 CLI 适配器是否原生消费 SEP-2640（io.modelcontextprotocol/skills）。
// 未原生支持的运行时自动降级为沙盒内 tar.gz 物化，避免重复写死分支。
func SupportsSkillsOverMCP(runtimeID string) bool {
	_ = strings.TrimSpace(runtimeID)
	return false
}
