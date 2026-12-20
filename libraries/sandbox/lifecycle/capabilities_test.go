package sandbox

import (
	"strings"
	"testing"
)

func TestValidateCapabilityLockAcceptsExactResolvedTopology(t *testing.T) {
	lock := testCapabilityLock()
	if err := ValidateCapabilityLock(lock); err != nil {
		t.Fatalf("ValidateCapabilityLock() error = %v", err)
	}
	content, err := CapabilityLockJSON(lock)
	if err != nil || strings.Contains(content, "connector-secret") {
		t.Fatalf("CapabilityLockJSON() = %q, %v", content, err)
	}
}

func TestValidateCapabilityLockRejectsFloatingOrAmbiguousRuntimeInputs(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*CapabilityLock)
		want   string
	}{
		{"floating skill", func(lock *CapabilityLock) { lock.Skills[0].Version = "latest" }, "exact SemVer"},
		{"wrong digest", func(lock *CapabilityLock) { lock.Skills[0].Digest = "sha256:abc" }, "sha256"},
		{"signed URL secret", func(lock *CapabilityLock) { lock.Skills[0].DownloadURL += "?token=secret" }, "without userinfo or fragment"},
		{"floating image", func(lock *CapabilityLock) { lock.LocalMCP[0].Image = "registry.example/jira:latest" }, "pinned by sha256"},
		{"unproxied remote", func(lock *CapabilityLock) { lock.RemoteMCP[0].EgressProxyURL = "" }, "egress proxy"},
		{"missing connector", func(lock *CapabilityLock) { lock.ConnectorBindings = lock.ConnectorBindings[:1] }, "is not bound"},
		{"unknown stage capability", func(lock *CapabilityLock) { lock.StageProfiles[0].Skills = []string{"unknown"} }, "unknown skill"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lock := testCapabilityLock()
			test.mutate(&lock)
			if err := ValidateCapabilityLock(lock); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ValidateCapabilityLock() error = %v, want %q", err, test.want)
			}
		})
	}
}

func testCapabilityLock() CapabilityLock {
	digest := "sha256:" + strings.Repeat("a", 64)
	return CapabilityLock{
		Version: CapabilityLockVersion,
		Skills: []SkillBundleLock{{
			ID: "tidemind/product-spec", SkillName: "product-spec", Version: "1.2.3", Digest: digest,
			BlobRef: "skills/tidemind/product-spec/1.2.3", DownloadURL: "http://registry.fusion.svc/blobs/product-spec", EntryPoint: "SKILL.md", Required: true,
		}},
		LocalMCP: []LocalMCPLock{{
			ID: "tidemind/jira", ServerName: "jira", Version: "2.0.0", Image: "registry.example/jira@" + digest,
			Transport: "streamable-http", Port: 18081, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true, ConnectorSlots: []string{"jira"},
		}},
		RemoteMCP: []RemoteMCPLock{{
			ID: "tidemind/git", ServerName: "git", Version: "1.0.0", URL: "https://git.example.com", Transport: "streamable-http",
			ProxyPort: 18082, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true, ConnectorSlots: []string{"git"},
			CredentialHeaders: map[string]string{"Authorization": "FUSION_MCP_GIT_AUTHORIZATION"},
			EgressProxyURL:    "http://control-plane.fusion.svc:8082", EgressProxyTaskID: "task-1", EgressProxyTokenEnv: "FUSION_MCP_EGRESS_TOKEN",
		}},
		ConnectorBindings: []ConnectorBindingLock{
			{CapabilityID: "tidemind/jira", Slot: "jira", ConnectorID: "jira-prod", Revision: 4},
			{CapabilityID: "tidemind/git", Slot: "git", ConnectorID: "git-prod", Revision: 2},
		},
		StageProfiles: []StageCapabilityProfile{{WorkNodeID: "implement", Skills: []string{"tidemind/product-spec"}, MCP: []string{"tidemind/jira", "tidemind/git"}}},
	}
}
