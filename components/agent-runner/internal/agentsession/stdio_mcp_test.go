package agentsession

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func TestNativeStdioMCPUsesExplicitArgvAndRedactsPersonalEnvironment(t *testing.T) {
	t.Parallel()
	server := native.MCPServer{Name: "local-tools", Type: "stdio", Command: "npx", Args: []string{"--yes", "example"}, Env: map[string]string{"TOKEN": "personal-secret"}}
	result, err := harness.NativeMCPServers([]native.MCPServer{server})
	if err != nil || len(result) != 1 || result[0].Stdio == nil || result[0].Stdio.Command != "npx" || result[0].Stdio.Env[0].Value != "personal-secret" {
		t.Fatal(result, err)
	}
	if !slices.Contains(requestSecrets(native.RunRequest{MCPServers: []native.MCPServer{server}}), "personal-secret") {
		t.Fatal("stdio secret missing from redaction")
	}
	if _, err = harness.NativeMCPServers([]native.MCPServer{server, server}); err == nil {
		t.Fatal("duplicate server accepted")
	}
	for _, change := range []func(*native.MCPServer){func(s *native.MCPServer) { s.Command = "npx example" }, func(s *native.MCPServer) { s.URL = "https://example.com" }, func(s *native.MCPServer) { s.Headers = []native.HTTPHeader{{Name: "X", Value: "x"}} }, func(s *native.MCPServer) { s.Name = "bad/name" }, func(s *native.MCPServer) { s.Type = "http" }} {
		copy := server
		change(&copy)
		if _, err = harness.NativeMCPServers([]native.MCPServer{copy}); err == nil {
			t.Fatal("invalid stdio accepted")
		}
	}
}

// 共享 wire fixture 同时由 Pi ACP SDK 的 JSON-RPC 入口校验，避免仅 Go 内部 nil/空切片测试。
func TestZeroArgumentStdioMCPSerializesAnACPArray(t *testing.T) {
	t.Parallel()
	fixture, err := os.ReadFile("../../../../libraries/harness/agentruntime/npm/pi-acp/test/zero-args-session.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected any
	if err = json.Unmarshal(fixture, &expected); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {}} {
		servers, err := harness.NativeMCPServers([]native.MCPServer{{Name: "zero-args", Type: "stdio", Command: "/usr/bin/true", Args: args}})
		if err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(acp.NewSessionRequest{Cwd: "/workspace", McpServers: servers})
		if err != nil {
			t.Fatal(err)
		}
		var actual any
		if err = json.Unmarshal(wire, &actual); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("session/new wire differs from ACP array fixture: %s", wire)
		}
	}
}
