package sandbox

import (
	"strings"
	"testing"
)

func groupSpec() SandboxSpec {
	spec := agentRunSpec()
	spec.Purpose, spec.OwnerID, spec.WorkspaceID, spec.AgentRun = PurposeGroup, "group-a", "", nil
	spec.PersistentWorkspace = &PersistentWorkspace{Reference: "group-pvc-a", Identity: "uid-a", BootstrapOwnerID: "group-a", BootstrapEnvironmentID: "group-env-a"}
	spec.Bootstrap.Runtime.Command = []string{"/app/fusion-harness", "sandbox"}
	return spec
}

func TestGroupPurposeRequiresGroupBoundDurableWorkspace(t *testing.T) {
	spec := groupSpec()
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := spec.SpecDigest(); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func(*SandboxSpec)
		want   string
	}{
		{"owner missing", func(s *SandboxSpec) { s.OwnerID = "" }, "group owner"},
		{"workspace", func(s *SandboxSpec) { s.WorkspaceID = "personal" }, "no workspace"},
		{"repository", func(s *SandboxSpec) { s.Bootstrap.Repository.URL = "https://example.com/r.git" }, "repository"},
		{"volume missing", func(s *SandboxSpec) { s.PersistentWorkspace = nil }, "persistent workspace"},
		{"volume identity missing", func(s *SandboxSpec) { s.PersistentWorkspace.Identity = "" }, "identity-bound"},
		{"personal volume", func(s *SandboxSpec) { s.PersistentWorkspace.BootstrapOwnerID = "alice" }, "owned by the group"},
		{"volume environment missing", func(s *SandboxSpec) { s.PersistentWorkspace.BootstrapEnvironmentID = "" }, "persistent workspace"},
		{"volume reference missing", func(s *SandboxSpec) { s.PersistentWorkspace.Reference = "" }, "reference"},
		{"run binding", func(s *SandboxSpec) { s.AgentRun = &AgentRunBinding{RunID: "run", Incarnation: 1} }, "only agent-run"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			candidate := groupSpec()
			tc.mutate(&candidate)
			if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v want=%s", err, tc.want)
			}
		})
	}
}
