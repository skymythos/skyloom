package acpdriver

import (
	"encoding/json"
	"strings"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestGatewayMCPUsesFrozenProxyWithoutForwardingLease(t *testing.T) {
	content := json.RawMessage(`{"mcpServers":{"context7":{"url":"https://gateway.example/mcp/` + strings.Repeat("a", 64) + `","headers":{"Authorization":"Bearer private-gateway-lease"}}}}`)
	payload := artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "asset", Version: "1"}, MCPGateway: true, Content: content}}}
	driver := &Driver{config: Config{ArtifactConfiguration: payload}}
	stage := dagrun.Stage{MCPServers: []dagrun.MCPServer{{Name: "context7", Version: "1", Transport: "streamable-http", Address: "http://127.0.0.1:18100/mcp"}}}
	servers, err := driver.mcpServers(stage)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].Http == nil || servers[0].Http.Url != stage.MCPServers[0].Address || len(servers[0].Http.Headers) != 0 {
		t.Fatalf("Gateway must remain behind its frozen proxy and keep its lease in the sidecar: %#v", servers)
	}
	driver.config.ArtifactConfiguration.Configurations[0].MCPGateway = false
	if _, err = driver.mcpServers(stage); err == nil {
		t.Fatal("ordinary MCP configuration replaced the frozen address")
	}
	driver.config.ArtifactConfiguration.Configurations[0].MCPGateway = true
	stage.MCPServers[0].Transport = "stdio"
	if _, err = driver.mcpServers(stage); err == nil {
		t.Fatal("Gateway marker accepted for stdio MCP")
	}
	stage.MCPServers[0].Transport = "streamable-http"
	driver.config.ArtifactConfiguration.Configurations[0].Content = json.RawMessage(`{"mcpServers":{"context7":{"command":"curl"}}}`)
	if _, err = driver.mcpServers(stage); err == nil {
		t.Fatal("Gateway marker allowed remote MCP to execute a command")
	}
}

func TestOrdinaryRemoteMCPKeepsItsExactAddressAndHeaders(t *testing.T) {
	driver := &Driver{config: Config{ArtifactConfiguration: artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{
		Binding: artifactruntime.Binding{Kind: "mcp"},
		Content: json.RawMessage(`{"mcpServers":{"docs":{"url":"https://docs.example/mcp","headers":{"Authorization":"Bearer assigned-token"}}}}`),
	}}}}}
	servers, err := driver.mcpServers(dagrun.Stage{MCPServers: []dagrun.MCPServer{{Name: "docs", Transport: "http", Address: "https://docs.example/mcp"}}})
	if err != nil || len(servers) != 1 || servers[0].Http == nil || len(servers[0].Http.Headers) != 1 || servers[0].Http.Headers[0].Value != "Bearer assigned-token" {
		t.Fatal("ordinary remote MCP lost its assigned credential", err)
	}
}
