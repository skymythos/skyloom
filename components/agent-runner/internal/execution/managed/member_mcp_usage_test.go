package managed

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	runner "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func assertPersistedMemberMCPProgress(t *testing.T, events []api.Event) {
	t.Helper()
	var nativeKinds, usageStatuses []string
	for _, event := range events {
		switch event.Type {
		case "agent.acp":
			var progress native.Event
			if json.Unmarshal(event.Data, &progress) != nil {
				t.Fatalf("invalid progress: %+v", event)
			}
			nativeKinds = append(nativeKinds, progress.Kind)
		case native.RuntimeUsageEventType:
			var usage native.RuntimeUsageEvent
			if json.Unmarshal(event.Data, &usage) != nil || usage.ID != "asset" || usage.Version != "1.0.0" || usage.Name != "tools" || usage.CallID != "lookup-one" {
				t.Fatalf("invalid frozen usage: %s", event.Data)
			}
			usageStatuses = append(usageStatuses, usage.Status)
		}
	}
	if strings.Join(nativeKinds, ",") != "session,thought,tool,tool,message" || strings.Join(usageStatuses, ",") != "in_progress,completed" {
		t.Fatalf("progress=%v usage=%v", nativeKinds, usageStatuses)
	}
}

func TestMemberRemoteMCPExecutionPreservesFrozenIdentity(t *testing.T) {
	root := t.TempDir()
	legacy := NewSupervisorManagedEngine("user-1", root, nil)
	proxy := filepath.Join(t.TempDir(), "fake-mcp-proxy")
	script := "#!/bin/sh\nGO_WANT_MANAGED_MCP_PROXY=1 exec \"" + os.Args[0] + "\" -test.run=TestManagedMCPProxyHelper -- \"$@\"\n"
	if err := os.WriteFile(proxy, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	setTestMCPProxyCommand(legacy, proxy)
	observed := make(chan native.RunRequest, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input native.RunRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		observed <- input
		_ = json.NewEncoder(w).Encode(native.Event{Kind: "message", Text: "天气查询完成"})
		_ = json.NewEncoder(w).Encode(native.Event{Kind: "completed"})
	})
	engine := newTestMemberEngine(legacy, handler, 1)
	defer engine.Close()
	request := managedEngineTestRequest()
	request.RuntimeID, request.ActionMode = "codex", "confirm_each"
	request.Capabilities = runner.CapabilityLock{Version: runner.CapabilityLockVersion, RemoteMCP: []runner.RemoteMCPLock{{ID: "weather-asset", Version: "2.3.4", ServerName: "get-weather", URL: "https://weather.example/mcp", Transport: "streamable-http", ProxyPort: 18083, EndpointPath: "/mcp", HealthPath: "/healthz", EgressProxyURL: "http://proxy.internal", EgressProxyTaskID: "task", EgressProxyTokenEnv: "EGRESS_TOKEN"}}, StageProfiles: []runner.StageCapabilityProfile{{WorkNodeID: managedWorkNodeID, MCP: []string{"weather-asset"}}}}
	request.MCPSecrets = map[string]map[string]string{"weather-asset": {"EGRESS_TOKEN": "egress"}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result, err := engine.Start(ctx, request, filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID))
	if err != nil || result.State != managedrole.StateWorking {
		t.Fatalf("remote member execution failed: %+v %v", result, err)
	}
	select {
	case input := <-observed:
		assertMemberRemoteMCPRequest(t, input)
	case <-ctx.Done():
		t.Fatal("member execution request was not observed")
	}
}

func assertMemberRemoteMCPRequest(t *testing.T, input native.RunRequest) {
	t.Helper()
	if len(input.MCPServers) != 1 {
		t.Fatalf("remote MCP server missing: %+v", input.MCPServers)
	}
	server := input.MCPServers[0]
	if server.Name != "get-weather" || server.CapabilityID != "weather-asset" || server.CapabilityName != "get-weather" || server.ReleaseVersion != "2.3.4" {
		t.Fatalf("remote frozen identity lost: %+v", server)
	}
	if !strings.HasPrefix(server.URL, "http://127.0.0.1:") || !strings.HasSuffix(server.URL, "/mcp") {
		t.Fatalf("remote MCP did not use the local proxy: %+v", server)
	}
}

func TestMemberMCPUsageBindingsComeFromFrozenLocks(t *testing.T) {
	request := managedrole.StartRequest{Capabilities: runner.CapabilityLock{
		RemoteMCP: []runner.RemoteMCPLock{{ID: "remote", Version: "2", ServerName: "get-weather", URL: "https://private.example", CredentialHeaders: map[string]string{"Authorization": "PRIVATE"}}},
		StdioMCP:  []runner.StdioMCPLock{{ID: "local", Version: "1", ServerName: "search", Command: "node"}},
	}}
	got := memberMCPIdentities(request)
	want := []native.MCPToolIdentity{{ID: "remote", Name: "get-weather", ReleaseVersion: "2", Server: "get-weather"}, {ID: "local", Name: "search", ReleaseVersion: "1", Server: "search"}}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("binding[%d]=%+v", index, got[index])
		}
	}
}
