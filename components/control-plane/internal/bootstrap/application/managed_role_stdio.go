package application

import (
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func renderedManagedStdio(configuration artifactruntime.Configuration, resolved assetlibrary.ResolvedCapability, runtime assetlibrary.RemoteMCP) (renderedManagedMCP, error) {
	source := resolved.MCP.Source
	lock := sandbox.StdioMCPLock{ID: configuration.Binding.ID, ServerName: runtime.Name, Version: configuration.Binding.Version, Digest: "sha256:" + resolved.Digest, Command: source.Command, Args: source.StaticArguments(), EnvKeys: source.EnvironmentKeys(), Required: true}
	if configuration.MCPGateway || runtime.URL != "" || len(runtime.Headers) > 0 {
		return renderedManagedMCP{}, errInvalidManagedRolePreparation
	}
	if err := mcpstdio.Match(mcpstdio.Server{Command: runtime.Source.Command, Args: runtime.Source.Args, Env: runtime.Source.Env}, lock); err != nil {
		return renderedManagedMCP{}, err
	}
	return renderedManagedMCP{RemoteMCP: runtime, Stdio: &lock, StdioEnv: runtime.Source.Env}, nil
}
