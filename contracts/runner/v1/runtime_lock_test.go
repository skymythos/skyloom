package runnerv1

import (
	"strings"
	"testing"
)

func TestCapabilityLockValidatesFrozenRuntimeInput(t *testing.T) {
	t.Parallel()
	lock := CapabilityLock{
		Version: CapabilityLockVersion,
		Skills: []SkillBundleLock{{
			ID: "tidemind/tdd", SkillName: "tdd", Version: "1.0.0",
			Digest: "sha256:" + strings.Repeat("a", 64), BlobRef: "skills/tdd/1.0.0",
			DownloadURL: "https://registry.example/skills/tdd", EntryPoint: "SKILL.md", Required: true,
		}},
		StageProfiles: []StageCapabilityProfile{{WorkNodeID: "code", Skills: []string{"tidemind/tdd"}}},
	}
	if err := ValidateCapabilityLock(lock); err != nil {
		t.Fatalf("validate frozen capability lock: %v", err)
	}
	lock.Skills[0].Version = "latest"
	if err := ValidateCapabilityLock(lock); err == nil {
		t.Fatal("accepted floating capability version")
	}
}

func TestToolchainLockValidatesFrozenRuntimeInput(t *testing.T) {
	t.Parallel()
	kinds := []ToolchainKind{ToolchainJava, ToolchainGo, ToolchainRust, ToolchainPython, ToolchainNodeJS, ToolchainMaven, ToolchainGradle}
	components := make([]ToolchainComponent, 0, len(kinds))
	endpoints := make(map[ToolchainKind]string, len(kinds))
	for _, kind := range kinds {
		components = append(components, ToolchainComponent{
			Kind: kind, ReleaseID: string(kind) + "-approved", Version: "1.0.0", Platform: "linux/amd64",
			RunnerImageDigest: "sha256:" + strings.Repeat("b", 64),
		})
		endpoints[kind] = "https://packages.example/" + string(kind)
	}
	lock := ToolchainLock{
		SchemaVersion: ToolchainLockVersion, RepositoryRevision: strings.Repeat("c", 40), PolicyRevision: 1, Platform: "linux/amd64",
		Components: components, SourceProfile: FrozenSourceProfile{ID: "enterprise", Revision: 1, Endpoints: endpoints},
	}
	if err := lock.Validate(); err != nil {
		t.Fatalf("validate frozen toolchain lock: %v", err)
	}
	firstDigest, err := lock.Digest()
	if err != nil || firstDigest == "" {
		t.Fatalf("digest frozen toolchain lock: %q, %v", firstDigest, err)
	}
	reversed := lock
	reversed.Components = append([]ToolchainComponent(nil), lock.Components...)
	for left, right := 0, len(reversed.Components)-1; left < right; left, right = left+1, right-1 {
		reversed.Components[left], reversed.Components[right] = reversed.Components[right], reversed.Components[left]
	}
	if secondDigest, digestErr := reversed.Digest(); digestErr != nil || secondDigest != firstDigest {
		t.Fatalf("canonical digest = %q, %v; want %q", secondDigest, digestErr, firstDigest)
	}
	lock.Components = lock.Components[:len(lock.Components)-1]
	if err := lock.Validate(); err == nil {
		t.Fatal("accepted incomplete toolchain lock")
	}
}
