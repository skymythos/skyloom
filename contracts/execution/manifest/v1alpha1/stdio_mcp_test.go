package v1alpha1

import "testing"

func TestManifestStdioMCPDoesNotRequireHTTPAddress(t *testing.T) {
	m := validManifest()
	m.Spec.Flow.WorkNodes[0].MCPServers = []MCPServer{{Name: "local-tools", Version: "1.0.0", Transport: "stdio", Command: "npx", Args: []string{"example"}, EnvKeys: []string{"TOKEN"}}}
	if _, _, err := Encode(m); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*MCPServer){func(s *MCPServer) { s.Address = "https://example.com" }, func(s *MCPServer) { s.Command = "npx example" }, func(s *MCPServer) { s.Headers = map[string]Header{"Authorization": {Value: "secret"}} }, func(s *MCPServer) { s.Transport = "streamable-http" }} {
		server := m.Spec.Flow.WorkNodes[0].MCPServers[0]
		change(&server)
		copy := validManifest()
		copy.Spec.Flow.WorkNodes[0].MCPServers = []MCPServer{server}
		if Validate(copy) == nil {
			t.Fatal("invalid stdio manifest accepted")
		}
	}
}
