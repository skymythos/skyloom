package runnerv1

import (
	"strings"
	"testing"
)

func gatewayCapabilityLock() CapabilityLock {
	return CapabilityLock{Version: CapabilityLockVersion, RemoteMCP: []RemoteMCPLock{{
		MCPGateway: true, ID: "asset-id", ServerName: "tickets", Version: "1.0.0",
		URL:       "https://gateway.example/mcp/" + strings.Repeat("a", 64),
		Transport: "streamable-http", ProxyPort: 18100, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true,
		CredentialHeaders: map[string]string{"Authorization": "FUSION_ARTIFACT_MCP_0123456789ABCDEF"},
	}}, StageProfiles: []StageCapabilityProfile{{WorkNodeID: "worknode", MCP: []string{"asset-id"}}}}
}

func TestGatewayCapabilityLockUsesOnlyBindingEndpointAndLease(t *testing.T) {
	if err := ValidateCapabilityLock(gatewayCapabilityLock()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*RemoteMCPLock){
		"no marker":      func(s *RemoteMCPLock) { s.MCPGateway = false },
		"path":           func(s *RemoteMCPLock) { s.URL = "https://gateway.example/mcp/short" },
		"path prefix":    func(s *RemoteMCPLock) { s.URL = "https://gateway.example/prefix/mcp/" + strings.Repeat("a", 64) },
		"escaped path":   func(s *RemoteMCPLock) { s.URL = "https://gateway.example/%6dcp/" + strings.Repeat("a", 64) },
		"query":          func(s *RemoteMCPLock) { s.URL += "?token=x" },
		"userinfo":       func(s *RemoteMCPLock) { s.URL = "https://user@gateway.example/mcp/" + strings.Repeat("a", 64) },
		"egress":         func(s *RemoteMCPLock) { s.EgressProxyURL = "http://proxy:8082" },
		"task id":        func(s *RemoteMCPLock) { s.EgressProxyTaskID = "task" },
		"egress token":   func(s *RemoteMCPLock) { s.EgressProxyTokenEnv = "TOKEN" },
		"header":         func(s *RemoteMCPLock) { s.CredentialHeaders = map[string]string{"X-API-Key": "SECRET"} },
		"lease":          func(s *RemoteMCPLock) { s.CredentialHeaders = map[string]string{"Authorization": "UPSTREAM_TOKEN"} },
		"transport":      func(s *RemoteMCPLock) { s.Transport = "sse" },
		"local endpoint": func(s *RemoteMCPLock) { s.EndpointPath = "/upstream" },
	} {
		t.Run(name, func(t *testing.T) {
			lock := gatewayCapabilityLock()
			change(&lock.RemoteMCP[0])
			if err := ValidateCapabilityLock(lock); err == nil {
				t.Fatal("unsafe gateway lock accepted")
			}
		})
	}
	lock := gatewayCapabilityLock()
	lock.RemoteMCP[0].CredentialHeaders = nil
	if err := ValidateCapabilityLock(lock); err != nil {
		t.Fatal("preparation requires a credential before its lease exists", err)
	}
}

func TestLegacyRemoteCapabilityStillRequiresEgressBoundary(t *testing.T) {
	lock := gatewayCapabilityLock()
	remote := &lock.RemoteMCP[0]
	remote.MCPGateway = false
	remote.URL = "https://upstream.example/mcp"
	remote.CredentialHeaders = map[string]string{"X-API-Key": "UPSTREAM_TOKEN"}
	remote.EgressProxyURL = "http://proxy:8082"
	remote.EgressProxyTaskID = "task"
	remote.EgressProxyTokenEnv = "EGRESS_TOKEN"
	if err := ValidateCapabilityLock(lock); err != nil {
		t.Fatal(err)
	}
	remote.EgressProxyTaskID = ""
	if err := ValidateCapabilityLock(lock); err == nil {
		t.Fatal("legacy egress boundary removed")
	}
}
