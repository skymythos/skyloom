package agentsession

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

func TestPiPlanningConfigurationRestoresAfterReadOnlyTurn(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(strings.Replace(fixture, "assert authenticated; ", "", 1)), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"pi": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	input := native.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "pi", RuntimeGeneration: 7, Model: native.Model{Protocol: "anthropic-messages", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m", Capabilities: modelv1.Capabilities{ContextWindowTokens: 10000, MaxOutputTokens: 1000}}, Prompt: "one", ActionMode: "automatic", WorkMode: "plan"}
	if body := serveRunBody(t, manager.Handler(), input); findConfigurationEvent(t, body).CurrentWorkMode != "plan" {
		t.Fatalf("Pi plan unavailable: %s", body)
	}
	input.TurnID, input.WorkMode = "turn-2", "default"
	if body := serveRunBody(t, manager.Handler(), input); findConfigurationEvent(t, body).CurrentWorkMode != "default" {
		t.Fatalf("Pi default not restored: %s", body)
	}
	contents, err := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-1", "modes"))
	if err != nil || string(contents) != "default\nplan\ndefault\n" {
		t.Fatalf("Pi modes=%q error=%v", contents, err)
	}
}

func coordinatorMCPFixture(t *testing.T) native.MCPServer {
	t.Helper()
	server := native.MCPServer{Name: "skymythos-role-coordinator", URL: "http://127.0.0.1:1/mcp"}
	if path := os.Getenv("FUSION_COORDINATOR_MCP_FIXTURE"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &server); err != nil {
			t.Fatal(err)
		}
	}
	return server
}

func TestCoordinatorMCPWireStartsAllRuntimesWithoutPlatformTrust(t *testing.T) {
	server := coordinatorMCPFixture(t)
	if server.Name != "skymythos-role-coordinator" || len(server.ReadOnlyTools) != 0 {
		t.Fatal("coordinator inherited platform query trust")
	}
	for _, runtimeID := range []string{"codex", "claude", "pi"} {
		t.Run(runtimeID, func(t *testing.T) {
			runCoordinatorMCPRuntime(t, runtimeID, server)
		})
	}
}

func runCoordinatorMCPRuntime(t *testing.T, runtimeID string, server native.MCPServer) {
	t.Helper()
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	guard := "elif method=='session/new': assert p['mcpServers'][0]['name']=='skymythos-role-coordinator'; assert 'fusion.io/readOnlyTools' not in p['mcpServers'][0].get('_meta',{}); "
	adapter := strings.Replace(fixture, "assert authenticated; ", "", 1)
	adapter = strings.Replace(adapter, "elif method=='session/new': ", guard, 1)
	if err := os.WriteFile(script, []byte(adapter), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{runtimeID: {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	protocol := "anthropic-messages"
	if runtimeID == "codex" {
		protocol = "openai-responses"
	}
	request := native.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: runtimeID, RuntimeGeneration: 7, Model: native.Model{Protocol: protocol, BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "automatic", MCPServers: []native.MCPServer{server}}
	events := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), request)))
	if events[len(events)-1].Kind != "completed" {
		t.Fatalf("coordinator MCP blocked startup: %+v", events)
	}
}

func TestPlatformMCPQueryMetadataIsExplicitAndCannotBeClaimedBySelectedServers(t *testing.T) {
	t.Parallel()
	server := native.MCPServer{Name: "skymythos-platform", URL: "http://platform/mcp", ReadOnlyTools: []string{"system_skill_read__v1"}}
	servers, err := harness.NativeMCPServers([]native.MCPServer{server})
	if err != nil || len(servers) != 1 || servers[0].Http == nil || servers[0].Http.Meta["fusion.io/readOnlyTools"] == nil {
		t.Fatalf("trusted queries missing: %+v %v", servers, err)
	}
	for _, change := range []func(*native.MCPServer){
		func(value *native.MCPServer) { value.Name = "selected-one" },
		func(value *native.MCPServer) { value.CapabilityID = "external" },
		func(value *native.MCPServer) { value.ReadOnlyTools = []string{"bad\nname"} },
		func(value *native.MCPServer) { value.ReadOnlyTools = []string{"read", "read"} },
		func(value *native.MCPServer) { value.Type, value.Command, value.URL = "stdio", "npx", "" },
	} {
		copy := server
		change(&copy)
		if _, err := harness.NativeMCPServers([]native.MCPServer{copy}); err == nil {
			t.Fatalf("untrusted query declaration accepted: %+v", copy)
		}
	}
}

func TestLegacyLarkMCPReadOnlyMetadataIsRejected(t *testing.T) {
	t.Parallel()
	server := native.MCPServer{Name: "fusion-lark-readonly", URL: "https://control.example/mcp/lark", ReadOnlyTools: []string{"lark_connections_list__v1", "lark_messages_search__v1"}}
	if _, err := harness.NativeMCPServers([]native.MCPServer{server}); err == nil {
		t.Fatal("legacy Lark MCP query trust accepted")
	}
}
