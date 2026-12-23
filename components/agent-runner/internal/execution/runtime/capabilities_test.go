package taskruntime

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func runtimeCapabilitySnapshot() *executionmanifest.ExecutionCapabilitySnapshot {
	s := &executionmanifest.ExecutionCapabilitySnapshot{TargetKind: executionmanifest.ExecutionTargetSandbox, TargetID: "pool", ObservedAt: time.Now().UTC(), ManifestVersion: executionmanifest.APIVersion, Platform: runtime.GOOS + "/" + runtime.GOARCH, Evidence: "declared", Profile: executionmanifest.ExecutionProfileCapabilities{ID: "coding", Revision: "1", RuntimeID: "codex", SupportedRuntimeIDs: []string{"codex", "pi"}, ModelID: "model", ModelSource: executionmanifest.ModelSourcePlatform, Unattended: true}, Features: executionmanifest.ExecutionFeatures{Skills: executionmanifest.CapabilitySupported, MCP: executionmanifest.CapabilitySupported, Subagents: executionmanifest.CapabilitySupported, SystemEnvironment: executionmanifest.CapabilitySupported}}
	s.Seal()
	return s
}

func TestSandboxExecutionCapabilitiesRequireInstalledCLIAndAdapter(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "fixture-cli")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	config := ACPConfig{NativeCommands: map[string]string{"codex": binary, "pi": binary}, Commands: map[string][]string{"codex": agentruntime.CommandOverride("codex", binary), "pi": agentruntime.CommandOverride("pi", binary)}}
	snapshot := runtimeCapabilitySnapshot()
	if err := config.ValidateExecutionCapabilities(snapshot); err != nil {
		t.Fatal(err)
	}
	config.NativeCommands["pi"] = filepath.Join(t.TempDir(), "missing-pi")
	if err := config.ValidateExecutionCapabilities(snapshot); err == nil || !strings.Contains(err.Error(), "executable unavailable") {
		t.Fatalf("missing advertised CLI accepted: %v", err)
	}
	config.NativeCommands["pi"] = binary
	config.Commands["pi"] = []string{filepath.Join(t.TempDir(), "missing-adapter")}
	if err := config.ValidateExecutionCapabilities(snapshot); err == nil {
		t.Fatal("missing advertised adapter accepted")
	}
}

func TestSandboxExecutionCapabilitiesRejectPlatformRegistryAndToolchainMismatch(t *testing.T) {
	for name, mutate := range map[string]func(*executionmanifest.ExecutionCapabilitySnapshot, *ACPConfig){
		"platform": func(s *executionmanifest.ExecutionCapabilitySnapshot, c *ACPConfig) {
			s.Platform = "other/architecture"
		},
		"registry": func(s *executionmanifest.ExecutionCapabilitySnapshot, c *ACPConfig) {
			s.Profile.RuntimeID = "not-installed"
		},
		"toolchain": func(s *executionmanifest.ExecutionCapabilitySnapshot, c *ACPConfig) {
			platform := "linux/amd64"
			if s.Platform == platform {
				platform = "linux/arm64"
			}
			c.Toolchain = capabilityToolchain(platform)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := runtimeCapabilitySnapshot()
			config := ACPConfig{}
			mutate(s, &config)
			if name == "toolchain" {
				if err := config.Toolchain.Validate(); err != nil {
					t.Fatalf("fixture toolchain: %v", err)
				}
			}
			s.Seal()
			if err := config.ValidateExecutionCapabilities(s); err == nil {
				t.Fatal("inconsistent execution environment accepted")
			}
		})
	}
	if err := (ACPConfig{}).ValidateExecutionCapabilities(nil); err != nil {
		t.Fatalf("historical contract rejected: %v", err)
	}
}

func capabilityToolchain(platform string) runnerv1.ToolchainLock {
	lock := runnerv1.ToolchainLock{SchemaVersion: runnerv1.ToolchainLockVersion, RepositoryRevision: strings.Repeat("a", 40), PolicyRevision: 1, Platform: platform, SourceProfile: runnerv1.FrozenSourceProfile{ID: "sources", Revision: 1, Endpoints: map[runnerv1.ToolchainKind]string{}}}
	for _, kind := range []runnerv1.ToolchainKind{runnerv1.ToolchainJava, runnerv1.ToolchainGo, runnerv1.ToolchainRust, runnerv1.ToolchainPython, runnerv1.ToolchainNodeJS, runnerv1.ToolchainMaven, runnerv1.ToolchainGradle} {
		lock.Components = append(lock.Components, runnerv1.ToolchainComponent{Kind: kind, ReleaseID: string(kind) + "-one", Version: "1.0.0", Platform: platform, RunnerImageDigest: "sha256:" + strings.Repeat("b", 64)})
		lock.SourceProfile.Endpoints[kind] = "https://packages.example.test"
	}
	return lock
}
