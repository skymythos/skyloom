package remotetask

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func stdioArtifactFixture() (artifactruntime.Payload, CapabilityResolution) {
	lock := sandbox.StdioMCPLock{ID: "asset", ServerName: "tools", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64), Command: "node", Args: []string{"server.js"}, EnvKeys: []string{"TOKEN"}, Required: true}
	resolution := CapabilityResolution{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, StdioMCP: []sandbox.StdioMCPLock{lock}, StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "allowed", MCP: []string{"asset"}}, {WorkNodeID: "denied"}}}}
	payload := artifactruntime.Payload{EnvironmentID: "default", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "asset", Version: "1.0.0", TemplateVersion: "1.0.0"}, Content: json.RawMessage(`{"mcpServers":{"tools":{"command":"node","args":["server.js"],"env":{"TOKEN":"personal"}}}}`)}}}
	return payload, resolution
}
func TestWorkflowStdioConfigurationUsesFrozenCommandAndStageProfiles(t *testing.T) {
	payload, resolution := stdioArtifactFixture()
	if err := applyArtifactMCPConfiguration(payload, &resolution); err != nil {
		t.Fatal(err)
	}
	raw, err := rawCapabilityLock(resolution.Lock, payload)
	if err != nil || len(raw.StdioMCP) != 1 {
		t.Fatal(raw, err)
	}
	_, allowed := manifestStageCapabilities(persistedRecord{CapabilityLock: resolution.Lock}, "allowed")
	_, denied := manifestStageCapabilities(persistedRecord{CapabilityLock: resolution.Lock}, "denied")
	if len(allowed) != 1 || allowed[0].Transport != "stdio" || allowed[0].Command != "node" || allowed[0].Address != "" || len(denied) != 0 {
		t.Fatal(allowed, denied)
	}
	selection := artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{payload.Configurations[0].Binding}}
	if err = validateArtifactConfigurationSelection(selection, resolution.Lock); err != nil {
		t.Fatal(err)
	}
	if !capabilityLocked(resolution.Lock, "asset") {
		t.Fatal("stdio capability missing")
	}
	for _, content := range []string{`{"mcpServers":{"tools":{"command":"other","args":["server.js"],"env":{"TOKEN":"personal"}}}}`, `{"mcpServers":{"tools":{"command":"node","args":["other.js"],"env":{"TOKEN":"personal"}}}}`, `{"mcpServers":{"tools":{"command":"node","args":["server.js"],"env":{"EXTRA":"personal"}}}}`, `{"mcpServers":{"other":{"command":"node"}}}`} {
		payload.Configurations[0].Content = json.RawMessage(content)
		if applyArtifactMCPConfiguration(payload, &resolution) == nil {
			t.Fatal("modified command or key accepted")
		}
	}
	payload, resolution = stdioArtifactFixture()
	payload.Configurations[0].MCPGateway = true
	if applyArtifactMCPConfiguration(payload, &resolution) == nil {
		t.Fatal("Gateway marker accepted for stdio")
	}
}
