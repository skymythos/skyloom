package acpharness

import (
	"strings"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func NativeMCPTool(runtimeID string, meta map[string]any, raw any, servers []native.MCPToolIdentity) (string, string) {
	switch runtimeID {
	case "pi":
		fields, _ := meta["fusion.io/mcp"].(map[string]any)
		server, _ := fields["server"].(string)
		tool, _ := fields["tool"].(string)
		return server, tool
	case "codex":
		if meta["is_mcp_tool_call"] != true {
			return "", ""
		}
		fields, _ := raw.(map[string]any)
		server, _ := fields["server"].(string)
		tool, _ := fields["tool"].(string)
		return server, tool
	case "claude":
		fields, _ := meta["claudeCode"].(map[string]any)
		name, _ := fields["toolName"].(string)
		return ClaudeMCPTool(name, servers)
	case "deepseek":
		fields, _ := meta["fusion/dsh-tool"].(map[string]any)
		name, _ := fields["name"].(string)
		return ClaudeMCPTool(name, servers)
	case "qwen":
		name, _ := meta["toolName"].(string)
		return ClaudeMCPTool(name, servers)
	default:
		return "", ""
	}
}

func ObservedMCPStatus(runtimeID, status string, output any) string {
	if runtimeID != "codex" || status != "completed" {
		return status
	}
	fields, _ := output.(map[string]any)
	result, _ := fields["result"].(map[string]any)
	if fields["error"] != nil || result["isError"] == true {
		return "failed"
	}
	return status
}

// Claude 将服务器编码在工具名中；多个前缀命中时不能猜测归属。
func ClaudeMCPTool(name string, servers []native.MCPToolIdentity) (string, string) {
	var server, tool string
	for _, candidate := range servers {
		prefix := "mcp__" + candidate.Server + "__"
		if strings.HasPrefix(name, prefix) {
			if server != "" {
				return "", ""
			}
			server, tool = candidate.Server, strings.TrimPrefix(name, prefix)
		}
	}
	return server, tool
}
