package capabilityprovisioner

import (
	"context"
	"reflect"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func marketplaceStdioLock(asset assetlibrary.ResolvedCapability) sandbox.StdioMCPLock {
	source := asset.MCP.Source
	return sandbox.StdioMCPLock{ID: asset.Ref.AssetID, ServerName: asset.MCP.Name, Version: asset.Ref.Version, Digest: "sha256:" + asset.Digest, Command: source.Command, Args: source.StaticArguments(), EnvKeys: source.EnvironmentKeys(), Required: true}
}

func appendResolvedStdio(asset ResolvedAsset, result *Result, profile *sandbox.StageCapabilityProfile) error {
	lock := *asset.Stdio
	if asset.MCPGateway || asset.URL != "" || len(asset.Headers) > 0 || lock.ID != asset.ID || lock.Version != asset.Version || lock.Digest != "sha256:"+asset.Digest {
		return ErrInvalidMCP
	}
	if err := mcpstdio.Match(mcpstdio.Server{Command: lock.Command, Args: lock.Args, Env: asset.StdioEnv}, lock); err != nil {
		return err
	}
	lock.Required = asset.Required
	result.Lock.StdioMCP = append(result.Lock.StdioMCP, lock)
	material := sandbox.SecretMaterial{}
	for key, value := range asset.StdioEnv {
		material[key] = []byte(value)
	}
	result.MCPSecrets[asset.ID] = material
	profile.MCP = append(profile.MCP, asset.ID)
	return nil
}

func (p *Provisioner) verifyFrozenStdioMCP(ctx context.Context, principal identity.Principal, workspace string, servers []sandbox.StdioMCPLock) error {
	for _, server := range servers {
		asset, err := p.marketplaceMCP(ctx, principal, workspace, server.ID, server.Version)
		if err != nil {
			return err
		}
		if asset.MCP.Source.Type != "local_mcp" {
			return frozenCapabilityMismatch(server.ID, server.Version)
		}
		expected := marketplaceStdioLock(asset)
		expected.Required = server.Required
		if !reflect.DeepEqual(expected, server) {
			return frozenCapabilityMismatch(server.ID, server.Version)
		}
	}
	return nil
}
