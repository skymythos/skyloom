package managed

import (
	"encoding/json"
	"strings"
	"testing"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	runner "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func TestManagedStdioUsesOnlyLockedPersonalEnvironment(t *testing.T) {
	lock := runner.StdioMCPLock{ID: "asset", ServerName: "tools", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64), Command: "node", Args: []string{"server.js"}, EnvKeys: []string{"TOKEN"}, Required: true}
	request := managedrole.StartRequest{Capabilities: runner.CapabilityLock{Version: runner.CapabilityLockVersion, StdioMCP: []runner.StdioMCPLock{lock}, StageProfiles: []runner.StageCapabilityProfile{{WorkNodeID: "managed-role", MCP: []string{"asset"}}}}, MCPSecrets: map[string]map[string]string{"asset": {"TOKEN": "personal"}}}
	servers, err := managedStdioServers(request)
	if err != nil || len(servers) != 1 || servers[0].Env["TOKEN"] != "personal" || servers[0].Type != "stdio" || servers[0].CapabilityID != lock.ID || servers[0].CapabilityName != lock.ServerName || servers[0].ReleaseVersion != lock.Version {
		t.Fatal(servers, err)
	}
	payload, err := managedArtifactPayload(request, nil)
	if err != nil || len(payload.Configurations) != 1 || !strings.Contains(string(payload.Configurations[0].Content), "personal") {
		t.Fatal(payload, err)
	}
	raw, _ := json.Marshal(request.Capabilities)
	if strings.Contains(string(raw), "personal") {
		t.Fatal("secret leaked into lock")
	}
	request.MCPSecrets["asset"]["EXTRA"] = "other"
	if _, err = managedStdioServers(request); err == nil {
		t.Fatal("extra env key accepted")
	}
	if _, err = managedArtifactPayload(request, nil); err == nil {
		t.Fatal("invalid env produced payload")
	}
}

func addManagedStdioFixture(request *managedrole.StartRequest) {
	request.Capabilities = runner.CapabilityLock{Version: runner.CapabilityLockVersion, StdioMCP: []runner.StdioMCPLock{{ID: "asset", ServerName: "tools", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64), Command: "node", Args: []string{"server.js"}, EnvKeys: []string{"TOKEN"}, Required: true}}, StageProfiles: []runner.StageCapabilityProfile{{WorkNodeID: managedWorkNodeID, MCP: []string{"asset"}}}}
	request.MCPSecrets = map[string]map[string]string{"asset": {"TOKEN": "member-private"}}
}
func TestManagedFlowCarriesFrozenStdioIdentityWithoutSecrets(t *testing.T) {
	request := managedEngineTestRequest()
	addManagedStdioFixture(&request)
	stage, err := managedStageRequest("exec-1", "/tmp/ws", "/tmp/rt", "/tmp/att", "/tmp/out", request, nil, managedResolvedModel(request))
	if err != nil || len(stage.MCPServers) != 1 || stage.MCPServers[0].Command != "node" {
		t.Fatal(stage, err)
	}
	if err = request.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(stage)
	if strings.Contains(string(raw), "member-private") {
		t.Fatal("secret in stage")
	}
}

func TestManagedZeroArgumentStdioMCPWritesArrayOnACPWire(t *testing.T) {
	request := managedEngineTestRequest()
	addManagedStdioFixture(&request)
	request.Capabilities.StdioMCP[0].Args = nil
	servers, err := managedStdioServers(request)
	if err != nil {
		t.Fatal(err)
	}
	acpServers, err := harness.NativeMCPServers(servers)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(acpServers)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"args":[]`) {
		t.Fatalf("invalid managed ACP zero-argument wire: %s", wire)
	}
	payload, err := managedArtifactPayload(request, nil)
	if err != nil {
		t.Fatal(err)
	}
	var content struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		}
	}
	if err = json.Unmarshal(payload.Configurations[0].Content, &content); err != nil {
		t.Fatal(err)
	}
	if content.MCPServers["tools"].Command != "node" || len(content.MCPServers["tools"].Args) != 0 {
		t.Fatal("zero-argument payload drifted")
	}
}
