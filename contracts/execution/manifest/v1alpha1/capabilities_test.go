package v1alpha1

import (
	"strings"
	"testing"
	"time"
)

func testExecutionCapabilities(stage Stage) *ExecutionCapabilitySnapshot {
	s := &ExecutionCapabilitySnapshot{TargetKind: ExecutionTargetSandbox, TargetID: "sandbox-pool", ObservedAt: time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC), ManifestVersion: APIVersion, Platform: "linux/arm64", Evidence: "declared", Profile: ExecutionProfileCapabilities{ID: stage.Agent.Model.Profile, Revision: "revision-1", RuntimeID: stage.Agent.Runtime.Name, ModelID: stage.Agent.Model.Name, ModelSource: ModelSourcePlatform, Unattended: true}, Features: ExecutionFeatures{Skills: CapabilitySupported, MCP: CapabilityUnsupported, Subagents: CapabilityUnknown, SystemEnvironment: CapabilityUnsupported}}
	s.Seal()
	return s
}

func TestExecutionCapabilitiesRevisionAndFreshness(t *testing.T) {
	s := testExecutionCapabilities(validManifest().Spec.Flow.WorkNodes[0])
	if err := s.ValidateForPlanning(s.ObservedAt); err != nil {
		t.Fatal(err)
	}
	revision := s.Revision
	s.ObservedAt = s.ObservedAt.Add(time.Minute)
	s.Seal()
	if s.Revision != revision {
		t.Fatal("observation time changed revision")
	}
	if err := s.ValidateForPlanning(s.ObservedAt.Add(6 * time.Minute)); err == nil {
		t.Fatal("stale planning capability accepted")
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("historical frozen snapshot rejected: %v", err)
	}
	s.Profile.ModelID = "other"
	if err := s.Validate(); err == nil {
		t.Fatal("tampered profile accepted")
	}
}

func TestManifestRejectsUnsupportedExecutionFeatures(t *testing.T) {
	for name, mutate := range map[string]func(*Stage){
		"MCP":                func(s *Stage) { s.MCPServers = []MCPServer{{Name: "search"}} },
		"subagents unknown":  func(s *Stage) { s.Agent.Runtime.Settings.SubagentsEnabled = true },
		"system environment": func(s *Stage) { s.Environment = []EnvironmentVariable{{Name: "TOKEN", ValueFromSystemEnv: "TOKEN"}} },
		"runtime":            func(s *Stage) { s.Agent.Runtime.Name = "unavailable" },
		"model":              func(s *Stage) { s.Agent.Model.Name = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			manifest := validManifest()
			manifest.Spec.ExecutionCapabilities = testExecutionCapabilities(manifest.Spec.Flow.WorkNodes[0])
			mutate(&manifest.Spec.Flow.WorkNodes[0])
			if err := Validate(manifest); err == nil {
				t.Fatal("unsupported manifest accepted")
			}
		})
	}
}

func TestExecutionCapabilitiesRoundTripAndClone(t *testing.T) {
	manifest := validManifest()
	s := testExecutionCapabilities(manifest.Spec.Flow.WorkNodes[0])
	s.Profile.SupportedRuntimeIDs = []string{s.Profile.RuntimeID}
	s.Seal()
	manifest.Spec.ExecutionCapabilities = s
	content, digest, err := Encode(manifest)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeStrict(content, digest)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Spec.ExecutionCapabilities.Revision != s.Revision {
		t.Fatal("capabilities lost in manifest")
	}
	clone := s.Clone()
	clone.Profile.SupportedRuntimeIDs[0] = "changed"
	if s.Profile.SupportedRuntimeIDs[0] == "changed" {
		t.Fatal("clone aliases mutable runtime list")
	}
}

func TestLocalExecutionCannotBroadenRuntimeSelection(t *testing.T) {
	s := testExecutionCapabilities(validManifest().Spec.Flow.WorkNodes[0])
	s.TargetKind = ExecutionTargetMachine
	s.Evidence = "observed"
	s.Profile.ModelSource = ModelSourceLocalCLI
	s.Profile.CLIExecutableSHA256 = strings.Repeat("a", 64)
	s.Profile.AdapterExecutableSHA256 = strings.Repeat("b", 64)
	s.Profile.SupportedRuntimeIDs = []string{"codex", "claude"}
	s.Seal()
	if err := s.Validate(); err == nil {
		t.Fatal("local profile allowed other CLI")
	}
}
