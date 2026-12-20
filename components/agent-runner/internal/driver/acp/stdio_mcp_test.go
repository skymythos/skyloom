package acpdriver

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestWorkflowStdioMCPUsesOnlyStageAssignedFrozenCommand(t *testing.T) {
	stage := dagrun.Stage{MCPServers: []dagrun.MCPServer{{Name: "tools", Version: "1.0.0", Transport: "stdio", Command: "node", Args: []string{"server.js"}, EnvKeys: []string{"TOKEN"}}}}
	d := &Driver{config: Config{ArtifactConfiguration: artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "asset", Version: "1.0.0"}, Content: json.RawMessage(`{"mcpServers":{"tools":{"command":"node","args":["server.js"],"env":{"TOKEN":"private"}}}}`)}}}}}
	result, err := d.mcpServers(stage)
	if err != nil || len(result) != 1 || result[0].Stdio == nil || result[0].Stdio.Env[0].Value != "private" {
		t.Fatal(result, err)
	}
	denied, err := d.mcpServers(dagrun.Stage{})
	if err != nil || len(denied) > 0 {
		t.Fatal("unassigned MCP exposed", denied, err)
	}
	for _, content := range []string{`{"mcpServers":{"tools":{"command":"other","args":["server.js"],"env":{"TOKEN":"private"}}}}`, `{"mcpServers":{"tools":{"command":"node","args":["changed.js"],"env":{"TOKEN":"private"}}}}`, `{"mcpServers":{"tools":{"command":"node","args":["server.js"],"env":{"EXTRA":"private"}}}}`, `{"mcpServers":{"tools":{"url":"https://example.com"}}}`} {
		d.config.ArtifactConfiguration.Configurations[0].Content = json.RawMessage(content)
		if _, err = d.mcpServers(stage); err == nil {
			t.Fatal("runtime replacement accepted")
		}
	}
}

func TestStdioMCPStderrIsRedactedBeforeFailurePersistence(t *testing.T) {
	d := &Driver{config: Config{ArtifactConfiguration: artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp"}, Content: json.RawMessage(`{"mcpServers":{"tools":{"command":"node","env":{"UNSUSPICIOUS_NAME":"personal-credential"}}}}`)}}}}}
	failure := d.processError(Adapter{RuntimeID: "pi"}, errors.New("connection failed"), "stderr: personal-credential")
	if strings.Contains(failure.Error(), "personal-credential") || !strings.Contains(failure.Error(), "connection failed") {
		t.Fatal("unsafe failure diagnostic", failure)
	}
}

func TestWorkflowZeroArgumentStdioMCPWritesArrayOnACPWire(t *testing.T) {
	d := &Driver{config: Config{ArtifactConfiguration: artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp"}, Content: json.RawMessage(`{"mcpServers":{"tools":{"command":"/usr/bin/true"}}}`)}}}}}
	servers, err := d.mcpServers(dagrun.Stage{MCPServers: []dagrun.MCPServer{{Name: "tools", Transport: "stdio", Command: "/usr/bin/true"}}})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(servers)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"args":[]`) {
		t.Fatalf("invalid ACP zero-argument wire: %s", wire)
	}
}
