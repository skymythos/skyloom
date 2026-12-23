package application

import (
	"net/url"
	"os"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func trustedManagedGateway(endpoint string) bool {
	target, err := url.Parse(endpoint)
	if err != nil || target.RawPath != "" || target.ForceQuery {
		return false
	}
	client, err := mcpgateway.New(os.Getenv("FUSION_MCP_GATEWAY_URL"), os.Getenv("FUSION_MCP_GATEWAY_TOKEN"))
	return err == nil && client.TrustedEndpoint(endpoint)
}

func managedGatewayBearer(value string) bool {
	return strings.HasPrefix(value, "Bearer ") && len(value) > 7 && !strings.ContainsAny(value, "\r\n\x00")
}

func validateRenderedManagedMCP(remote assetlibrary.RemoteMCP, gateway bool, sourceURL string) error {
	if !gateway {
		if remote.URL != sourceURL {
			return errInvalidManagedRolePreparation
		}
		return nil
	}
	if !trustedManagedGateway(remote.URL) || len(remote.Headers) != 1 || !managedGatewayBearer(remote.Headers["Authorization"]) {
		return errInvalidManagedRolePreparation
	}
	return nil
}

// managedRoleNeedsEgress 检查全部可信 Gateway 项后，才允许给旧远端签发 CONNECT。
// 只有 Gateway 的执行不读取开发环境，也不要求旧出口代理可用。
func managedRoleNeedsEgress(result capabilityprovisioner.Result) (bool, error) {
	ordinary := false
	for _, remote := range result.Lock.RemoteMCP {
		if !remote.MCPGateway {
			ordinary = true
			continue
		}
		if err := validateManagedGatewayLock(remote, result.MCPSecrets[remote.ID]); err != nil {
			return false, err
		}
		for _, binding := range result.Lock.ConnectorBindings {
			if binding.CapabilityID == remote.ID {
				return false, managedruntime.ErrInvalid
			}
		}
	}
	return ordinary, nil
}

func validateManagedGatewayLock(remote sandbox.RemoteMCPLock, material sandbox.SecretMaterial) error {
	lock := sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, RemoteMCP: []sandbox.RemoteMCPLock{remote}, StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: managedRoleWorkNodeID, MCP: []string{remote.ID}}}}
	if sandbox.ValidateCapabilityLock(lock) != nil || !trustedManagedGateway(remote.URL) || len(remote.ConnectorSlots) != 0 {
		return managedruntime.ErrInvalid
	}
	environment := remote.CredentialHeaders["Authorization"]
	if len(remote.CredentialHeaders) != 1 || len(material) != 1 || !managedGatewayBearer(string(material[environment])) {
		return managedruntime.ErrInvalid
	}
	return nil
}
