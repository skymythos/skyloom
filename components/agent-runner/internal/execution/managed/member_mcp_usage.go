package managed

import (
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func memberMCPIdentities(request managedrole.StartRequest) []native.MCPToolIdentity {
	var result []native.MCPToolIdentity
	for _, lock := range request.Capabilities.RemoteMCP {
		result = append(result, native.MCPToolIdentity{ID: lock.ID, Name: lock.ServerName, ReleaseVersion: lock.Version, Server: lock.ServerName})
	}
	for _, lock := range request.Capabilities.StdioMCP {
		result = append(result, native.MCPToolIdentity{ID: lock.ID, Name: lock.ServerName, ReleaseVersion: lock.Version, Server: lock.ServerName})
	}
	return result
}
