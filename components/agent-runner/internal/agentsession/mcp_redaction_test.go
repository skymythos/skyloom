package agentsession

import (
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestNativeMCPMetadataRedactsKnownSecretsWithoutChangingFrozenIdentity(t *testing.T) {
	t.Parallel()
	identity := &native.MCPToolIdentity{ID: "asset", ReleaseVersion: "1", Name: "Search", Server: "selected", Tool: "secret-token"}
	secrets := requestSecrets(native.RunRequest{MCPServers: []native.MCPServer{{Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer secret-token"}}}}})
	event := sanitizeEvent(native.Event{MCP: identity}, secrets)
	if event.MCP == nil || event.MCP.Tool != "[REDACTED]" || identity.Tool != "secret-token" {
		t.Fatalf("MCP metadata redaction failed or changed snapshot: %+v", event.MCP)
	}
}
