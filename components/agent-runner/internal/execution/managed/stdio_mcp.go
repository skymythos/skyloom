package managed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
)

func managedStdioServers(request managedrole.StartRequest) ([]native.MCPServer, error) {
	servers := make([]native.MCPServer, 0, len(request.Capabilities.StdioMCP))
	for _, lock := range request.Capabilities.StdioMCP {
		env := request.MCPSecrets[lock.ID]
		if err := mcpstdio.Match(mcpstdio.Server{Command: lock.Command, Args: lock.Args, Env: env}, lock); err != nil {
			return nil, err
		}
		servers = append(servers, native.MCPServer{Name: lock.ServerName, CapabilityID: lock.ID, CapabilityName: lock.ServerName, ReleaseVersion: lock.Version, Type: "stdio", Command: lock.Command, Args: append([]string(nil), lock.Args...), Env: env})
	}
	return servers, nil
}

func appendManagedStdioPayload(payload *artifactruntime.Payload, request managedrole.StartRequest) error {
	servers, err := managedStdioServers(request)
	if err != nil {
		return err
	}
	for index, server := range servers {
		lock := request.Capabilities.StdioMCP[index]
		content, err := json.Marshal(map[string]any{"mcpServers": map[string]any{server.Name: mcpstdio.Server{Command: server.Command, Args: server.Args, Env: server.Env}}})
		if err != nil {
			return err
		}
		sum := sha256.Sum256(content)
		payload.Configurations = append(payload.Configurations, artifactruntime.Configuration{Binding: artifactruntime.Binding{Kind: "mcp", ID: lock.ID, Version: lock.Version, TemplateVersion: lock.Version}, SnapshotID: lock.ID + "@" + lock.Version, Digest: hex.EncodeToString(sum[:]), Content: content})
	}
	return nil
}
