package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	integrations "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type managedStdioRuntime struct {
	content json.RawMessage
	gateway bool
}

func (r *managedStdioRuntime) ResolveRuntime(_ context.Context, _ identity.Principal, _, _ string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	return artifactruntime.Payload{EnvironmentID: selection.EnvironmentID, Configurations: []artifactruntime.Configuration{{Binding: selection.Artifacts[0], Content: r.content, MCPGateway: r.gateway}}}, nil
}
func TestManagedRoleLocalMCPUsesRuntimeEnvironmentAndRejectsReplacement(t *testing.T) {
	t.Parallel()
	catalog, ref, principal := managedAssetFixture()
	catalog.resolved.MCP = &assetlibrary.RemoteMCP{Name: "issues", Source: api.Source{Type: "local_mcp", Command: "npx", Args: []string{"example"}, Env: map[string]string{"TOKEN": "{{artifact.TOKEN}}"}}}
	runtime := &managedStdioRuntime{content: json.RawMessage(`{"mcpServers":{"issues":{"command":"npx","args":["example"],"env":{"TOKEN":"reader-private"}}}}`)}
	provisioner := &resolvedRecordingProvisioner{}
	preparer := managedRoleCapabilityPreparer{provisioner: provisioner, assets: managedRoleAssetDependencies{catalog: catalog, configurations: runtime}}
	request := managedRolePreparationRequest{TaskID: "task-stdio", WorkspaceID: "ws", ReleaseID: "role", ReleaseDigest: "sha256:role", Role: &assetlibrary.ManagedRoleSpec{AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Instructions: "Act", CapabilityRefs: []assetlibrary.ManagedCapabilityReference{ref}}}
	if _, err := preparer.Prepare(t.Context(), principal, request); err != nil {
		t.Fatal(err)
	}
	if len(provisioner.assets) != 1 || provisioner.assets[0].Stdio == nil || provisioner.assets[0].StdioEnv["TOKEN"] != "reader-private" || provisioner.assets[0].MCPGateway {
		t.Fatal("stdio parameters lost")
	}
	if need, err := managedRoleNeedsEgress(capabilityprovisioner.Result{}); err != nil || need {
		t.Fatal("local needs CONNECT", need, err)
	}
	runtime.gateway = true
	if _, err := preparer.Prepare(t.Context(), principal, request); err == nil {
		t.Fatal("forged Gateway marker accepted")
	}
	runtime.gateway = false
	for _, content := range []string{`{"mcpServers":{"issues":{"url":"https://wrong.example"}}}`, `{"mcpServers":{"issues":{"command":"other","args":["example"],"env":{"TOKEN":"reader-private"}}}}`, `{"mcpServers":{"issues":{"command":"npx","args":["example"],"env":{"EXTRA":"reader-private"}}}}`} {
		runtime.content = json.RawMessage(content)
		if _, err := preparer.Prepare(t.Context(), principal, request); err == nil {
			t.Fatal("replacement accepted")
		}
	}
}
func TestChatProjectsLocalMCPAsTransientStdio(t *testing.T) {
	t.Parallel()
	content := json.RawMessage(`{"mcpServers":{"tools":{"command":"npx","args":["example"],"env":{"TOKEN":"private"}}}}`)
	config := artifactruntime.Configuration{Binding: artifactruntime.Binding{ID: "asset"}, Content: content}
	server, err := integrations.SelectedMCPServer(config)
	if err != nil || server.Type != "stdio" || server.Command != "npx" || server.Env["TOKEN"] != "private" || server.URL != "" {
		t.Fatal(server, err)
	}
	config.MCPGateway = true
	if _, err = integrations.SelectedMCPServer(config); err == nil {
		t.Fatal("Gateway command accepted")
	}
}

func TestManagedRemoteMCPRejectsStdioFields(t *testing.T) {
	t.Parallel()
	for _, source := range []api.Source{
		{Command: "npx"},
		{Args: []string{"example"}},
		{Env: map[string]string{"TOKEN": "personal"}},
	} {
		remote := assetlibrary.RemoteMCP{Name: "issues", URL: "https://mcp.example.com/mcp", Source: source}
		if _, err := renderManagedRemoteMCP(remote, false, remote.URL); !errors.Is(err, errInvalidManagedRolePreparation) {
			t.Fatalf("remote MCP accepted stdio fields: %v", err)
		}
	}
}
