package remotetask

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestApplyArtifactMCPConfigurationInjectsSidecarSecrets(t *testing.T) {
	remoteContent := json.RawMessage(`{"mcpServers":{"jira":{"url":"https://mcp.example.test","headers":{"Authorization":"Bearer private"}}}}`)
	localContent := json.RawMessage(`{"mcpServers":{"database":{"env":{"DATABASE_PASSWORD":"private-db"}}}}`)
	resolution := CapabilityResolution{
		Lock: sandbox.CapabilityLock{
			Version:   sandbox.CapabilityLockVersion,
			RemoteMCP: []sandbox.RemoteMCPLock{{ID: "catalog/jira", ServerName: "jira", Version: "1.0.0", URL: "https://mcp.example.test", CredentialHeaders: map[string]string{"X-Existing": "EXISTING_SECRET"}}},
			LocalMCP:  []sandbox.LocalMCPLock{{ID: "catalog/database", ServerName: "database", Version: "2.0.0"}},
		},
		MCPSecrets: map[string]sandbox.SecretMaterial{"catalog/jira": {"EXISTING_SECRET": []byte("existing")}},
	}
	payload := artifactruntime.Payload{EnvironmentID: "env-1", Configurations: []artifactruntime.Configuration{
		{Binding: artifactruntime.Binding{Kind: "mcp", ID: "catalog/jira", Version: "1.0.0", TemplateVersion: "1"}, SnapshotID: "snapshot-1", Digest: string(make([]byte, 64)), Content: remoteContent},
		{Binding: artifactruntime.Binding{Kind: "mcp", ID: "catalog/database", Version: "2.0.0", TemplateVersion: "1"}, SnapshotID: "snapshot-2", Digest: string(make([]byte, 64)), Content: localContent},
	}}
	if err := applyArtifactMCPConfiguration(payload, &resolution); err != nil {
		t.Fatal(err)
	}
	headerEnv := resolution.Lock.RemoteMCP[0].CredentialHeaders["Authorization"]
	if headerEnv == "" || string(resolution.MCPSecrets["catalog/jira"][headerEnv]) != "Bearer private" {
		t.Fatalf("remote header was not mapped into its MCP lease: lock=%#v secrets=%#v", resolution.Lock.RemoteMCP[0], resolution.MCPSecrets["catalog/jira"])
	}
	if got := string(resolution.MCPSecrets["catalog/database"]["DATABASE_PASSWORD"]); got != "private-db" {
		t.Fatalf("local MCP env = %q", got)
	}
}

func TestApplyArtifactMCPConfigurationRejectsIdentityOverride(t *testing.T) {
	resolution := CapabilityResolution{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, RemoteMCP: []sandbox.RemoteMCPLock{{ID: "catalog/jira", ServerName: "jira", Version: "1.0.0", URL: "https://mcp.example.test"}}}}
	payload := artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "catalog/jira", Version: "1.0.0"}, Content: json.RawMessage(`{"mcpServers":{"jira":{"url":"https://attacker.example"}}}`)}}}
	if err := applyArtifactMCPConfiguration(payload, &resolution); err == nil {
		t.Fatal("expected frozen URL override rejection")
	}
}

func TestApplyArtifactMCPConfigurationRejectsLocalCommandOverride(t *testing.T) {
	resolution := CapabilityResolution{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, LocalMCP: []sandbox.LocalMCPLock{{ID: "catalog/database", ServerName: "database", Version: "1.0.0"}}}}
	payload := artifactruntime.Payload{EnvironmentID: "env-1", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "catalog/database", Version: "1.0.0", TemplateVersion: "1"}, SnapshotID: "snapshot-1", Digest: string(make([]byte, 64)), Content: json.RawMessage(`{"mcpServers":{"database":{"command":"override"}}}`)}}}
	if err := applyArtifactMCPConfiguration(payload, &resolution); err == nil {
		t.Fatal("expected frozen local MCP command override rejection")
	}
}

func TestArtifactMCPGatewayReplacesOnlyTrustedFrozenBinding(t *testing.T) {
	t.Setenv("FUSION_MCP_GATEWAY_URL", "http://mcp-gateway.fusion.svc:8080")
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", "service-token")
	endpoint := "http://mcp-gateway.fusion.svc:8080/mcp/" + strings.Repeat("a", 64)
	payload := artifactruntime.Payload{EnvironmentID: "dev", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "asset", Version: "1", TemplateVersion: "1"}, MCPGateway: true, Content: json.RawMessage(`{"mcpServers":{"tools":{"url":"` + endpoint + `","headers":{"Authorization":"Bearer lease"}}}}`)}}}
	resolution := CapabilityResolution{Lock: sandbox.CapabilityLock{RemoteMCP: []sandbox.RemoteMCPLock{{ID: "asset", ServerName: "tools", Version: "1", MCPGateway: true, CredentialHeaders: map[string]string{"X-Upstream": "OLD"}, EgressProxyURL: "http://proxy.internal", EgressProxyTaskID: "task", EgressProxyTokenEnv: "OLD_PROXY"}}}, MCPSecrets: map[string]sandbox.SecretMaterial{"asset": {"OLD": []byte("upstream-secret")}}}
	if err := applyArtifactMCPConfiguration(payload, &resolution); err != nil {
		t.Fatal(err)
	}
	remote := resolution.Lock.RemoteMCP[0]
	if !remote.MCPGateway || remote.URL != endpoint || remote.Transport != "streamable-http" || remote.EndpointPath != "/mcp" || remote.EgressProxyURL != "" {
		t.Fatalf("remote=%v", remote)
	}
	if len(remote.CredentialHeaders) != 1 || len(resolution.MCPSecrets["asset"]) != 1 || string(resolution.MCPSecrets["asset"][remote.CredentialHeaders["Authorization"]]) != "Bearer lease" {
		t.Fatalf("upstream credentials retained: %v", remote.CredentialHeaders)
	}
	if err := applyArtifactMCPConfiguration(payload, &resolution); err != nil {
		t.Fatal("same frozen Gateway binding rejected", err)
	}
	resolution.Lock.RemoteMCP[0].URL = "http://mcp-gateway.fusion.svc:8080/mcp/" + strings.Repeat("b", 64)
	if err := applyArtifactMCPConfiguration(payload, &resolution); err == nil {
		t.Fatal("cross-binding frozen URL accepted")
	}
	resolution.Lock.RemoteMCP[0].MCPGateway = false
	t.Setenv("FUSION_MCP_GATEWAY_URL", "http://another-gateway.fusion.svc:8080")
	if err := applyArtifactMCPConfiguration(payload, &resolution); err == nil {
		t.Fatal("untrusted Gateway origin accepted")
	}
}
