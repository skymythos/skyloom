package agentcli

import (
	"strconv"
	"testing"
)

func TestArtifactStdioRejectsInlineCommandAndForgedGateway(t *testing.T) {
	server := mcpServer{Command: "npx", Args: []string{"example"}, Env: map[string]string{"TOKEN": "personal"}}
	if err := validateArtifactMCPServer("tools", server, false); err != nil {
		t.Fatal(err)
	}
	if validateArtifactMCPServer("tools", server, true) == nil {
		t.Fatal("Gateway marker accepted for command")
	}
	server.Command = "npx example"
	if validateArtifactMCPServer("tools", server, false) == nil {
		t.Fatal("inline argv accepted")
	}
}

func TestArtifactMCPServerRejectsInvalidShapeAndExcessValues(t *testing.T) {
	for _, test := range []struct {
		name   string
		server mcpServer
	}{
		{"missing transport", mcpServer{}},
		{"both transports", mcpServer{Command: "npx", URL: "https://mcp.example/mcp"}},
		{"excess args", mcpServer{URL: "https://mcp.example/mcp", Args: make([]string, 33)}},
		{"excess env", mcpServer{URL: "https://mcp.example/mcp", Env: artifactMCPTestValues(33)}},
		{"excess headers", mcpServer{URL: "https://mcp.example/mcp", Headers: artifactMCPTestValues(33)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := validateArtifactMCPServer("tools", test.server, false); err == nil {
				t.Fatal("invalid server shape accepted")
			}
		})
	}
	server := mcpServer{URL: "https://mcp.example/mcp", Args: make([]string, 32), Env: artifactMCPTestValues(32), Headers: artifactMCPTestValues(32)}
	if err := validateArtifactMCPServer("tools", server, false); err != nil {
		t.Fatalf("maximum allowed values rejected: %v", err)
	}
	if err := validateArtifactMCPServer("invalid name", server, false); err == nil {
		t.Fatal("invalid name accepted")
	}
}

func artifactMCPTestValues(count int) map[string]string {
	values := make(map[string]string, count)
	for i := range count {
		values["KEY_"+strconv.Itoa(i)] = "value"
	}
	return values
}
