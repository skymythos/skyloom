package acpharness

import (
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"testing"
)

func TestTrustedSessionMCPOnlyAllowsLocalToolNames(t *testing.T) {
	endpoint := native.MCPServer{Name: native.SessionToolsServerName, URL: "http://127.0.0.1:1234/mcp", ReadOnlyTools: []string{native.SessionToolSkillRead, native.SessionToolPresentUI}}
	if _, err := NativeMCPServers([]native.MCPServer{endpoint}); err != nil {
		t.Fatal(err)
	}
	endpoint.ReadOnlyTools = []string{"arbitrary_tool__v1"}
	if _, err := NativeMCPServers([]native.MCPServer{endpoint}); err == nil {
		t.Fatal("untrusted tool accepted")
	}
	endpoint.ReadOnlyTools = []string{native.SessionToolSkillRead, native.SessionToolSkillRead}
	if _, err := NativeMCPServers([]native.MCPServer{endpoint}); err == nil {
		t.Fatal("duplicate tool accepted")
	}
}

func TestTrustedProjectMCPOnlyAllowsReadTools(t *testing.T) {
	endpoint := native.MCPServer{Name: "skymythos-project", URL: "http://127.0.0.1:1234/mcp", ReadOnlyTools: []string{native.SessionToolProjectMemoryRecall, native.SessionToolProjectThreadGet, native.SessionToolProjectThreadDeliveryGet}}
	if _, err := NativeMCPServers([]native.MCPServer{endpoint}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{native.SessionToolProjectMemoryRemember, native.SessionToolProjectThreadDeliveryCapture, native.SessionToolProjectThreadReview} {
		endpoint.ReadOnlyTools = []string{name}
		if _, err := NativeMCPServers([]native.MCPServer{endpoint}); err == nil {
			t.Fatalf("write tool %s marked readonly", name)
		}
	}
}
