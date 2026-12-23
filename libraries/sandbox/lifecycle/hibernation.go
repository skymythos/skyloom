package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// CheckpointSubPath is the PVC subPath reserved for checkpoint/restore state.
// Security invariant: NEVER mount CheckpointSubPath into user-visible
// /workspace or /home/fusion paths.
const CheckpointSubPath = ".fusion-checkpoint"

// ErrCheckpointIncompatible indicates a saved memory checkpoint cannot be
// safely restored onto the target runtime or node and must fall back to a
// clean cold start retaining the persistent workspace PVC.
var ErrCheckpointIncompatible = errors.New("sandbox checkpoint is incompatible with target runtime")

// HibernationCapability describes optional memory checkpoint/restore support
// advertised by a Provider.
type HibernationCapability struct {
	SupportsMemoryCheckpoint bool `json:"supportsMemoryCheckpoint"`
}

// CheckpointMetadata captures the immutable runtime, node, and resource fence
// attributes required to verify memory checkpoint compatibility before Wake.
type CheckpointMetadata struct {
	RunscVersion      string `json:"runscVersion"`
	NodeArch          string `json:"nodeArch"`
	CPUFeaturesHash   string `json:"cpuFeaturesHash"`
	RunnerImageDigest string `json:"runnerImageDigest"`
	CPULimitMillis    int    `json:"cpuLimitMillis"`
	MemoryLimitMiB    int    `json:"memoryLimitMiB"`
	SHA256            string `json:"sha256"`
}

// Validate checks that all checkpoint fence fields and archive digest are present.
func (c CheckpointMetadata) Validate() error {
	if err := c.validateRuntimeFields(); err != nil {
		return err
	}
	if !cleanNonEmptyToken(c.SHA256) {
		return errors.New("checkpoint sha256 digest is required")
	}
	return nil
}

// CompatibleWith strictly fences checkpoint restoration against expected
// runtime, node architecture, CPU features, runner image, and resource limits.
func (c CheckpointMetadata) CompatibleWith(expected CheckpointMetadata) error {
	if err := c.Validate(); err != nil {
		return fmt.Errorf("%w: invalid stored checkpoint metadata: %w", ErrCheckpointIncompatible, err)
	}
	if err := expected.validateRuntimeFields(); err != nil {
		return fmt.Errorf("%w: invalid expected checkpoint metadata: %w", ErrCheckpointIncompatible, err)
	}
	checks := []struct {
		label    string
		actual   string
		expected string
	}{
		{"runsc version", c.RunscVersion, expected.RunscVersion},
		{"node arch", c.NodeArch, expected.NodeArch},
		{"CPU features", c.CPUFeaturesHash, expected.CPUFeaturesHash},
		{"runner image digest", c.RunnerImageDigest, expected.RunnerImageDigest},
	}
	for _, check := range checks {
		if check.actual != check.expected {
			return fmt.Errorf("%w: %s mismatch", ErrCheckpointIncompatible, check.label)
		}
	}
	if c.CPULimitMillis != expected.CPULimitMillis || c.MemoryLimitMiB != expected.MemoryLimitMiB {
		return fmt.Errorf("%w: resource limits mismatch (%dm/%dMi != %dm/%dMi)", ErrCheckpointIncompatible, c.CPULimitMillis, c.MemoryLimitMiB, expected.CPULimitMillis, expected.MemoryLimitMiB)
	}
	if expected.SHA256 != "" && c.SHA256 != expected.SHA256 {
		return fmt.Errorf("%w: checkpoint sha256 mismatch", ErrCheckpointIncompatible)
	}
	return nil
}

func (c CheckpointMetadata) validateRuntimeFields() error {
	fields := []struct {
		name  string
		value string
	}{
		{"runscVersion", c.RunscVersion},
		{"nodeArch", c.NodeArch},
		{"cpuFeaturesHash", c.CPUFeaturesHash},
		{"runnerImageDigest", c.RunnerImageDigest},
	}
	for _, field := range fields {
		if !cleanNonEmptyToken(field.value) {
			return fmt.Errorf("checkpoint %s is required", field.name)
		}
	}
	if c.CPULimitMillis <= 0 || c.MemoryLimitMiB <= 0 {
		return errors.New("checkpoint CPU and memory limits must be positive")
	}
	return nil
}

func cleanNonEmptyToken(value string) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed != "" && trimmed == value && !strings.ContainsAny(value, "\r\n")
}

// HibernatableProvider is an optional provider capability for checkpoint-based
// hibernation and fast memory wake.
type HibernatableProvider interface {
	HibernationCapability(ctx context.Context, handle Handle) HibernationCapability
	Hibernate(ctx context.Context, handle Handle) error
	Wake(ctx context.Context, handle Handle) error
}
