package acpbot

import (
	"strings"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func boundedMCPIdentity(value string, limit int) bool {
	return value != "" && len(value) <= limit && !strings.ContainsAny(value, "\x00\r\n")
}

func (at *turnState) mcpToolIdentity(runtimeID, toolID string, meta map[string]any, raw any) *native.MCPToolIdentity {
	at.mu.Lock()
	defer at.mu.Unlock()
	if previous := at.tools[toolID].MCP; previous != nil {
		copy := *previous
		return &copy
	}
	server, tool := harness.NativeMCPTool(runtimeID, meta, raw, at.mcpServers)
	if !boundedMCPIdentity(tool, 256) {
		return nil
	}
	for _, candidate := range at.mcpServers {
		if candidate.Server == server {
			candidate.Tool = tool
			return &candidate
		}
	}
	return nil
}
