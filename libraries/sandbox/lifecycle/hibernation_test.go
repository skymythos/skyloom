package sandbox

import (
	"errors"
	"strings"
	"testing"
)

func validCheckpointMetadata() CheckpointMetadata {
	return CheckpointMetadata{
		RunscVersion:      "20260101.0",
		NodeArch:          "amd64",
		CPUFeaturesHash:   "avx2-sse42",
		RunnerImageDigest: "registry.example/fusion/runner@sha256:" + strings.Repeat("a", 64),
		CPULimitMillis:    2000,
		MemoryLimitMiB:    4096,
		SHA256:            "sha256:" + strings.Repeat("b", 64),
	}
}

func TestCheckpointSubPathNeverUserVisible(t *testing.T) {
	if CheckpointSubPath != ".fusion-checkpoint" {
		t.Fatalf("CheckpointSubPath = %q, want .fusion-checkpoint", CheckpointSubPath)
	}
	if strings.HasPrefix(CheckpointSubPath, "workspace") || strings.HasPrefix(CheckpointSubPath, "fusion") {
		t.Fatalf("CheckpointSubPath must stay outside workspace and fusion home subpaths: %q", CheckpointSubPath)
	}
}

func TestCheckpointMetadataValidateAndCompatibleWith(t *testing.T) {
	base := validCheckpointMetadata()
	if err := base.Validate(); err != nil {
		t.Fatalf("Validate() unexpected error: %v", err)
	}
	if err := base.CompatibleWith(base); err != nil {
		t.Fatalf("CompatibleWith(self) unexpected error: %v", err)
	}

	expectedWithoutArchiveDigest := base
	expectedWithoutArchiveDigest.SHA256 = ""
	if err := base.CompatibleWith(expectedWithoutArchiveDigest); err != nil {
		t.Fatalf("CompatibleWith(without expected sha256) unexpected error: %v", err)
	}

	negativeCases := []struct {
		name   string
		mutate func(stored, expected *CheckpointMetadata)
	}{
		{"runsc version mismatch", func(_, exp *CheckpointMetadata) { exp.RunscVersion = "20260201.0" }},
		{"node arch mismatch", func(_, exp *CheckpointMetadata) { exp.NodeArch = "arm64" }},
		{"cpu features mismatch", func(_, exp *CheckpointMetadata) { exp.CPUFeaturesHash = "avx512" }},
		{"runner image digest mismatch", func(_, exp *CheckpointMetadata) {
			exp.RunnerImageDigest = "registry.example/fusion/runner@sha256:" + strings.Repeat("c", 64)
		}},
		{"cpu limit mismatch", func(_, exp *CheckpointMetadata) { exp.CPULimitMillis = 4000 }},
		{"memory limit mismatch", func(_, exp *CheckpointMetadata) { exp.MemoryLimitMiB = 8192 }},
		{"archive sha256 mismatch", func(_, exp *CheckpointMetadata) { exp.SHA256 = "sha256:" + strings.Repeat("d", 64) }},
		{"missing stored sha256", func(stored, _ *CheckpointMetadata) { stored.SHA256 = "" }},
		{"missing expected runsc version", func(_, exp *CheckpointMetadata) { exp.RunscVersion = "" }},
		{"non-positive limits", func(_, exp *CheckpointMetadata) { exp.CPULimitMillis = 0 }},
		{"whitespace in token", func(stored, _ *CheckpointMetadata) { stored.NodeArch = "amd64\n" }},
	}

	for _, tc := range negativeCases {
		t.Run(tc.name, func(t *testing.T) {
			stored := base
			expected := base
			tc.mutate(&stored, &expected)
			err := stored.CompatibleWith(expected)
			if !errors.Is(err, ErrCheckpointIncompatible) {
				t.Fatalf("CompatibleWith() error = %v, want ErrCheckpointIncompatible", err)
			}
		})
	}
}

func TestSpecDigestBackwardsCompatibleWithEmptyPreferredNodeName(t *testing.T) {
	spec := SandboxSpec{
		Purpose:         PurposeDevelopment,
		InstallationID:  "fusion-local",
		SandboxID:       "dev-a",
		TaskID:          "dev-a",
		OwnerID:         "user-a",
		RuntimeRevision: 1,
		TemplateRef:     "dev@1",
		Resources:       ResourceRequirements{Requests: map[string]string{"cpu": "2"}},
		Bootstrap:       validBootstrapPlan(),
		RequiredFeatures: []Feature{
			FeatureLifecycle,
			FeatureBootstrap,
		},
	}
	spec.Bootstrap.Repository = RepositoryPlan{}
	withoutNode, err := spec.SpecDigest()
	if err != nil {
		t.Fatal(err)
	}
	specWithSameEmpty := spec
	specWithSameEmpty.PreferredNodeName = ""
	again, err := specWithSameEmpty.SpecDigest()
	if err != nil {
		t.Fatal(err)
	}
	if withoutNode != again {
		t.Fatalf("digest changed for empty PreferredNodeName: %q != %q", withoutNode, again)
	}
	spec.PreferredNodeName = "node-a"
	withNode, err := spec.SpecDigest()
	if err != nil {
		t.Fatal(err)
	}
	if withNode == withoutNode {
		t.Fatal("SpecDigest did not distinguish non-empty PreferredNodeName")
	}
	spec.PreferredNodeName = "node-a\nbad"
	if err := spec.Validate(); err == nil {
		t.Fatal("expected newline in PreferredNodeName to fail validation")
	}
}
