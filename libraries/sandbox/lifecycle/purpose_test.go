package sandbox

import (
	"strings"
	"testing"
	"time"
)

func agentRunSpec() SandboxSpec {
	return SandboxSpec{
		Purpose: PurposeAgentRun, InstallationID: "fusion-local-runs", SandboxID: "automation-" + strings.Repeat("a", 32) + "-1",
		TaskID: "automation-" + strings.Repeat("a", 32) + "-1", WorkspaceID: "ws-1", RuntimeRevision: 1, TemplateRef: "fusion-agents-worker",
		AgentRun: &AgentRunBinding{RunID: "automation-" + strings.Repeat("a", 32), Incarnation: 1},
		Bootstrap: BootstrapPlan{
			Runtime:     RuntimePlan{Image: "registry.example/fusion@sha256:" + strings.Repeat("b", 64)},
			Network:     NetworkIntent{EgressPolicy: EgressAllowAll},
			Readiness:   Readiness{HTTPPath: "/automation/healthz", Port: 8081, Timeout: time.Minute},
			AccessPorts: []AccessPort{{Name: "worker", Port: 8081, Exposure: AccessInternal}},
		},
		RequiredFeatures: []Feature{FeatureLifecycle, FeatureBootstrap},
	}
}

func TestAgentRunSpecNeedsNoRepository(t *testing.T) {
	spec := agentRunSpec()
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if _, err := spec.SpecDigest(); err != nil {
		t.Fatalf("SpecDigest() error = %v", err)
	}
}

func TestAgentRunSpecRejectsWrongIdentity(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*SandboxSpec)
		want   string
	}{
		{"missing workspace", func(s *SandboxSpec) { s.WorkspaceID = "" }, "requires a workspace ID"},
		{"owner", func(s *SandboxSpec) { s.OwnerID = "user-a" }, "must not declare an owner ID"},
		{"missing binding", func(s *SandboxSpec) { s.AgentRun = nil }, "run ID and a positive incarnation"},
		{"zero incarnation", func(s *SandboxSpec) { s.AgentRun.Incarnation = 0 }, "positive incarnation"},
		{"run ID not a label", func(s *SandboxSpec) { s.AgentRun.RunID = "run/1" }, "run ID"},
		{"workspace not a label", func(s *SandboxSpec) { s.WorkspaceID = "ws " }, "workspace ID"},
		{"repository", func(s *SandboxSpec) { s.Bootstrap.Repository.URL = "https://example.com/r.git" }, "must not declare a repository"},
		{"persistent workspace", func(s *SandboxSpec) {
			s.PersistentWorkspace = &PersistentWorkspace{Reference: "claim"}
		}, "persistent workspace"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			spec := agentRunSpec()
			binding := *spec.AgentRun
			spec.AgentRun = &binding
			test.mutate(&spec)
			if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Validate() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestOnlyAgentRunSpecDeclaresRunBinding(t *testing.T) {
	spec := agentRunSpec()
	spec.Purpose = PurposeDevelopment
	spec.WorkspaceID, spec.OwnerID = "", "user-a"
	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "agent run binding") {
		t.Fatalf("Validate() error = %v", err)
	}
	spec.Purpose = "unknown"
	spec.AgentRun = nil
	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "purpose is invalid") {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidLabelValue(t *testing.T) {
	for value, want := range map[string]bool{"a": true, "a.b_c-d": true, "": false, "-a": false, "a-": false, "a b": false, strings.Repeat("a", 64): false} {
		if got := validLabelValue(value); got != want {
			t.Errorf("validLabelValue(%q) = %v, want %v", value, got, want)
		}
	}
}
