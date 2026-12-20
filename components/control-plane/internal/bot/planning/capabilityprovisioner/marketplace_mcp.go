package capabilityprovisioner

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/google/uuid"
)

// MarketplaceMCPSource 只读取当前主体有权使用的精确发布版本，不解析 latest。
type MarketplaceMCPSource interface {
	ResolveCapability(context.Context, identity.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error)
}

// UseMarketplace 在组合根接入市场；Gateway 地址来自可信运行配置。
func (p *Provisioner) UseMarketplace(source MarketplaceMCPSource, gatewayURL string) {
	p.marketplace = source
	p.gatewayURL = strings.TrimRight(gatewayURL, "/")
}

func isMarketplaceMCP(id string) bool {
	_, err := uuid.Parse(id)
	return err == nil
}

func hasRegistryMCP(lock sandbox.CapabilityLock) bool {
	if len(lock.LocalMCP) > 0 {
		return true
	}
	for _, server := range lock.RemoteMCP {
		if !isMarketplaceMCP(server.ID) {
			return true
		}
	}
	return false
}

func (p *Provisioner) resolveRegistryCapabilities(ctx context.Context, principal identity.Principal, workspace string, references []capabilityregistry.CapabilityReference) (capabilityregistry.ResolveResult, error) {
	if len(references) == 0 {
		return capabilityregistry.ResolveResult{}, nil
	}
	return p.capabilities.Resolve(ctx, principal, capabilityregistry.ResolveRequest{WorkspaceID: workspace, References: references})
}

func (p *Provisioner) resolveMarketplaceMCP(ctx context.Context, principal identity.Principal, request Request, stages []plannedStage) ([]assetlibrary.ResolvedCapability, error) {
	references, err := marketplaceReferences(stages)
	if err != nil {
		return nil, err
	}
	result := []assetlibrary.ResolvedCapability{}
	for _, ref := range references {
		if !selectedMarketplaceMCP(request, ref) {
			return nil, fmt.Errorf("%w: marketplace MCP requires an exact environment binding", ErrCapabilityGap)
		}
		asset, err := p.marketplaceMCP(ctx, principal, request.WorkspaceID, ref.Name, ref.Version)
		if err != nil {
			return nil, err
		}
		if err := verifyMarketplaceAsset(*request.FrozenFlow, asset); err != nil {
			return nil, err
		}
		result = append(result, asset)
	}
	return result, nil
}

func marketplaceReferences(stages []plannedStage) ([]capabilityregistry.CapabilityReference, error) {
	values := []string{}
	for _, stage := range stages {
		values = append(values, stage.MCP...)
	}
	result := []capabilityregistry.CapabilityReference{}
	seen := map[string]string{}
	for _, value := range values {
		ref, err := parseMCPReference(value)
		if err != nil {
			return nil, err
		}
		if !isMarketplaceMCP(ref.Name) {
			continue
		}
		if version, exists := seen[ref.Name]; exists {
			if version != ref.Version {
				return nil, ErrInvalidMCP
			}
			continue
		}
		seen[ref.Name] = ref.Version
		result = append(result, ref)
	}
	return result, nil
}

func selectedMarketplaceMCP(request Request, ref capabilityregistry.CapabilityReference) bool {
	if request.ArtifactConfiguration == nil || request.ArtifactConfiguration.EnvironmentID == "" {
		return false
	}
	for _, binding := range request.ArtifactConfiguration.Artifacts {
		if binding.Kind == "mcp" && binding.ID == ref.Name && (binding.Version == ref.Version || binding.Version == "current") && binding.TemplateVersion != "" {
			return true
		}
	}
	return false
}

func (p *Provisioner) marketplaceMCP(ctx context.Context, principal identity.Principal, workspace, id, version string) (assetlibrary.ResolvedCapability, error) {
	if p.marketplace == nil || version == "latest" {
		return assetlibrary.ResolvedCapability{}, ErrInvalidConfig
	}
	ref := automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: id, Version: version}
	asset, err := p.marketplace.ResolveCapability(ctx, principal, workspace, ref)
	if err != nil {
		return assetlibrary.ResolvedCapability{}, err
	}
	if asset.Ref != ref || asset.MCP == nil || asset.MCP.Name == "" || len(asset.Digest) != 64 {
		return assetlibrary.ResolvedCapability{}, ErrInvalidMCP
	}
	if asset.MCP.Source.Type != "local_mcp" && p.gatewayURL == "" {
		return assetlibrary.ResolvedCapability{}, ErrInvalidConfig
	}
	return asset, nil
}

func verifyMarketplaceAsset(snapshot flowplanner.Snapshot, asset assetlibrary.ResolvedCapability) error {
	if len(snapshot.AuthorizedAssets) == 0 {
		return nil
	}
	for _, authorized := range snapshot.AuthorizedAssets {
		if authorized.Kind == flowplanner.PlanningAssetMCP && authorized.Name == asset.Ref.AssetID && authorized.Version == asset.Ref.Version {
			if authorized.Digest != asset.Digest {
				return ErrCapabilityDigest
			}
			return nil
		}
	}
	return ErrCapabilityGap
}

func (p *Provisioner) appendMarketplaceMCP(lock *sandbox.CapabilityLock, assets []assetlibrary.ResolvedCapability, names map[string]string, secrets map[string]sandbox.SecretMaterial) {
	for _, asset := range assets {
		if asset.MCP.Source.Type == "local_mcp" {
			lock.StdioMCP = append(lock.StdioMCP, marketplaceStdioLock(asset))
			names[asset.Ref.AssetID] = asset.Ref.AssetID
			continue
		}
		// 地址只接受环境服务准备的 Gateway 返回值，最终运行锁在配置应用后校验。
		server := marketplaceLock(asset, "", len(lock.RemoteMCP))
		lock.RemoteMCP = append(lock.RemoteMCP, server)
		names[asset.Ref.AssetID] = asset.Ref.AssetID
		secrets[asset.Ref.AssetID] = sandbox.SecretMaterial{}
	}
}

func marketplaceLock(asset assetlibrary.ResolvedCapability, endpoint string, index int) sandbox.RemoteMCPLock {
	return sandbox.RemoteMCPLock{
		MCPGateway: true,
		ID:         asset.Ref.AssetID, ServerName: asset.MCP.Name, Version: asset.Ref.Version,
		URL: endpoint, Transport: "streamable-http", ProxyPort: remoteMCPPortBase + index,
		EndpointPath: "/mcp", HealthPath: "/healthz", Required: true,
	}
}

func (p *Provisioner) verifyFrozenMarketplaceMCP(ctx context.Context, principal identity.Principal, workspace string, index int, server sandbox.RemoteMCPLock) error {
	asset, err := p.marketplaceMCP(ctx, principal, workspace, server.ID, server.Version)
	if err != nil {
		return err
	}
	expected := marketplaceLock(asset, server.URL, index)
	expected, err = p.frozenGatewayLock(expected, server)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, server) {
		return frozenCapabilityMismatch(server.ID, server.Version)
	}
	return nil
}

// frozenGatewayLock 只接受可信控制面写入的绑定标记和同源 Gateway 地址。
// 此处重验精确发布身份；后续环境渲染还会按当前 owner/environment 重建绑定。
func (p *Provisioner) frozenGatewayLock(expected, actual sandbox.RemoteMCPLock) (sandbox.RemoteMCPLock, error) {
	if !actual.MCPGateway {
		return expected, nil
	}
	client, err := mcpgateway.New(p.gatewayURL, "endpoint-validation")
	if err != nil || !client.TrustedEndpoint(actual.URL) {
		return sandbox.RemoteMCPLock{}, frozenCapabilityMismatch(actual.ID, actual.Version)
	}
	expected.MCPGateway = true
	expected.URL = actual.URL
	expected.Transport = "streamable-http"
	expected.EndpointPath = "/mcp"
	expected.HealthPath = "/healthz"
	expected.CredentialHeaders = actual.CredentialHeaders
	expected.EgressProxyURL = ""
	expected.EgressProxyTaskID = ""
	expected.EgressProxyTokenEnv = ""
	return expected, nil
}
