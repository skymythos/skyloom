package remotetask

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestCurrentMCPConfigurationAppliesToExactFrozenCapability(t *testing.T) {
	const id = "c5c66efe-a345-4eb4-b257-3499b679bd18"
	binding := artifactruntime.Binding{Kind: "mcp", ID: id, Version: "current", TemplateVersion: "0.0.0-save.1"}
	capabilities := CapabilityResolution{Lock: sandbox.CapabilityLock{RemoteMCP: []sandbox.RemoteMCPLock{{ID: id, ServerName: "tools", Version: "0.0.0-save.1", URL: "https://mcp.example.test"}}}}
	selection := artifactruntime.Selection{EnvironmentID: "dev", Artifacts: []artifactruntime.Binding{binding}}
	if err := validateArtifactConfigurationSelection(selection, capabilities.Lock); err != nil {
		t.Fatalf("current parameter binding rejected: %v", err)
	}
	payload := artifactruntime.Payload{EnvironmentID: "dev", Configurations: []artifactruntime.Configuration{{Binding: binding, Content: []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test","headers":{"Authorization":"Bearer personal-token"}}}}`)}}}
	if err := applyArtifactMCPConfiguration(payload, &capabilities); err != nil {
		t.Fatalf("current parameters could not apply to exact source: %v", err)
	}
	header := capabilities.Lock.RemoteMCP[0].CredentialHeaders["Authorization"]
	if header == "" || string(capabilities.MCPSecrets[id][header]) != "Bearer personal-token" || capabilities.Lock.RemoteMCP[0].Version != "0.0.0-save.1" {
		t.Fatal("personal parameters or exact capability snapshot changed")
	}
	selection.Artifacts[0].Version = "other-exact-version"
	if err := validateArtifactConfigurationSelection(selection, capabilities.Lock); err == nil {
		t.Fatal("unmatched exact parameter version was accepted")
	}
}
