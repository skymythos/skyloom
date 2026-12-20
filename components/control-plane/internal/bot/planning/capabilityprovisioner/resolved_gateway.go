package capabilityprovisioner

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// resolvedGatewayMCP 不执行上游地址策略；此地址必须属于组合根配置的 Gateway。
// 渲染后的参数只剩 Gateway lease，不允许把旧源凭据混入 sidecar。
func (p *Provisioner) resolvedGatewayMCP(asset ResolvedAsset, index int) (sandbox.RemoteMCPLock, sandbox.SecretMaterial, error) {
	client, err := mcpgateway.New(p.gatewayURL, "endpoint-validation")
	if err != nil || !validResolvedGatewayURL(client, asset.URL) || !validGatewayResolvedHeaders(asset.Headers) {
		return sandbox.RemoteMCPLock{}, nil, ErrInvalidMCP
	}
	name := sha256.Sum256([]byte(asset.ID))
	key := sha256.Sum256([]byte(asset.ID + "\x00Authorization"))
	environment := fmt.Sprintf("FUSION_ARTIFACT_MCP_%X", key[:8])
	remote := sandbox.RemoteMCPLock{
		MCPGateway: true, ID: asset.ID, ServerName: "asset-" + hex.EncodeToString(name[:8]),
		Version: asset.Version, URL: asset.URL, Transport: "streamable-http", ProxyPort: remoteMCPPortBase + index,
		EndpointPath: "/mcp", HealthPath: "/healthz", Required: asset.Required,
		CredentialHeaders: map[string]string{"Authorization": environment},
	}
	return remote, sandbox.SecretMaterial{environment: []byte(asset.Headers["Authorization"])}, nil
}

func validResolvedGatewayURL(client *mcpgateway.Client, endpoint string) bool {
	target, err := url.Parse(endpoint)
	return err == nil && target.RawPath == "" && !target.ForceQuery && client.TrustedEndpoint(endpoint)
}

func validGatewayResolvedHeaders(headers map[string]string) bool {
	bearer := headers["Authorization"]
	return len(headers) == 1 && strings.HasPrefix(bearer, "Bearer ") && len(bearer) > 7 && !strings.ContainsAny(bearer, "\r\n\x00")
}
