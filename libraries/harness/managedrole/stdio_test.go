package managedrole

import (
	runner "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"strings"
	"testing"
)

func TestStartAcceptsOnlySecretsBoundToFrozenStdioAsset(t *testing.T) {
	request := StartRequest{InvocationID: "invocation", WorkspaceID: "workspace", ConversationID: "conversation", SessionID: "session", TurnID: "turn", ReleaseID: "release", ReleaseDigest: "sha256:release", RolePrompt: "Role", Instruction: "Act", Model: Model{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, ProviderID: "openai", ModelID: "model", Protocol: "openai-responses", BaseURL: "https://model.example/v1", APIKey: "model-key"}}
	request.Capabilities = runner.CapabilityLock{Version: runner.CapabilityLockVersion, StdioMCP: []runner.StdioMCPLock{{ID: "asset", ServerName: "tools", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64), Command: "node", Args: []string{"tools.js"}, EnvKeys: []string{"TOKEN"}}}, StageProfiles: []runner.StageCapabilityProfile{{WorkNodeID: "work", MCP: []string{"asset"}}}}
	request.MCPSecrets = map[string]map[string]string{"asset": {"TOKEN": "current-owner"}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	request.MCPSecrets["unlocked"] = map[string]string{"TOKEN": "other"}
	if request.Validate() == nil {
		t.Fatal("unlocked secret accepted")
	}
}
