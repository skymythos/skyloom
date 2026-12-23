package agentsession

import (
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func trustedMCPServers(servers []native.MCPServer) []native.MCPToolIdentity {
	var result []native.MCPToolIdentity
	for _, server := range servers {
		if !boundedMCPIdentity(server.CapabilityID, 256) || !boundedMCPIdentity(server.ReleaseVersion, 128) {
			continue
		}
		name := server.CapabilityName
		if !boundedMCPIdentity(name, 256) {
			name = server.CapabilityID
		}
		result = append(result, native.MCPToolIdentity{ID: server.CapabilityID, Name: name, ReleaseVersion: server.ReleaseVersion, Server: server.Name})
	}
	return result
}

func readOnlyMCPTools(servers []native.MCPServer) map[string]map[string]bool {
	result := map[string]map[string]bool{}
	for _, server := range servers {
		addReadOnlyServerTools(result, server)
	}
	return result
}

func isTrustedReadOnlyServer(server native.MCPServer) bool {
	if server.Type == "stdio" || server.CapabilityID != "" || len(server.ReadOnlyTools) == 0 {
		return false
	}
	return server.Name == "skymythos-platform" || server.Name == native.SessionToolsServerName || server.Name == "skymythos-project"
}

func addReadOnlyServerTools(result map[string]map[string]bool, server native.MCPServer) {
	if !isTrustedReadOnlyServer(server) {
		return
	}
	tools := result[server.Name]
	if tools == nil {
		tools = map[string]bool{}
	}
	for _, name := range server.ReadOnlyTools {
		if allowedReadOnlyMCPTool(server.Name, name) {
			tools[name] = true
		}
	}
	if len(tools) > 0 {
		result[server.Name] = tools
	}
}

func allowedReadOnlyMCPTool(serverName, toolName string) bool {
	if !boundedMCPIdentity(toolName, 200) {
		return false
	}
	switch serverName {
	case native.SessionToolsServerName:
		return toolName == native.SessionToolSkillRead || toolName == native.SessionToolPresentUI
	case "skymythos-project":
		return toolName == native.SessionToolProjectMemoryRecall ||
			toolName == native.SessionToolProjectThreadGet ||
			toolName == native.SessionToolProjectThreadDeliveryGet ||
			toolName == native.SessionToolProjectThreadDispatchGet
	default:
		return true
	}
}

func boundedMCPIdentity(value string, limit int) bool {
	return value != "" && len(value) <= limit && !strings.ContainsAny(value, "\x00\r\n")
}

func mcpToolPolicies(servers []native.MCPServer) map[string]port.MCPServerToolPolicy {
	var out map[string]port.MCPServerToolPolicy
	for _, server := range servers {
		entry, ok := buildServerToolPolicy(server)
		if !ok {
			continue
		}
		if out == nil {
			out = make(map[string]port.MCPServerToolPolicy)
		}
		registerServerToolPolicy(out, server, entry)
	}
	return out
}

func buildServerToolPolicy(server native.MCPServer) (port.MCPServerToolPolicy, bool) {
	if server.CapabilityID == "" && server.DefaultToolPolicy == "" && len(server.ToolPolicies) == 0 {
		return port.MCPServerToolPolicy{}, false
	}
	def := ""
	if server.DefaultToolPolicy == "allow" || server.DefaultToolPolicy == "ask" {
		def = server.DefaultToolPolicy
	}
	tools := extractAllowedToolHints(server.ToolPolicies)
	if def == "" && len(tools) == 0 {
		return port.MCPServerToolPolicy{}, false
	}
	return port.MCPServerToolPolicy{Default: def, Tools: tools}, true
}

func extractAllowedToolHints(raw map[string]string) map[string]string {
	var tools map[string]string
	for name, hint := range raw {
		if !boundedMCPIdentity(name, 200) || (hint != "allow" && hint != "ask") {
			continue
		}
		if tools == nil {
			tools = make(map[string]string)
		}
		tools[name] = hint
	}
	return tools
}

func registerServerToolPolicy(out map[string]port.MCPServerToolPolicy, server native.MCPServer, entry port.MCPServerToolPolicy) {
	if boundedMCPIdentity(server.Name, 256) {
		out[server.Name] = entry
	}
	if boundedMCPIdentity(server.CapabilityID, 256) {
		out[server.CapabilityID] = entry
	}
}
