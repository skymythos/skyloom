package acpdriver

import (
	"errors"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	manifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
	acp "github.com/coder/acp-go-sdk"
)

func workflowStdioMCP(server manifest.MCPServer, runtime mcpRuntimeConfiguration) (acp.McpServer, error) {
	if server.Address != "" || runtime.URL != "" || len(runtime.Headers) > 0 {
		return acp.McpServer{}, errors.New("stdio MCP cannot carry a remote address")
	}
	lock := runnerv1.StdioMCPLock{Command: server.Command, Args: server.Args, EnvKeys: server.EnvKeys}
	if err := mcpstdio.Match(mcpstdio.Server{Command: runtime.Command, Args: runtime.Args, Env: runtime.Env}, lock); err != nil {
		return acp.McpServer{}, err
	}
	servers, err := harness.NativeMCPServers([]native.MCPServer{{Name: server.Name, Type: "stdio", Command: runtime.Command, Args: runtime.Args, Env: runtime.Env}})
	if err != nil {
		return acp.McpServer{}, err
	}
	return servers[0], nil
}
