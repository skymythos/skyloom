package agentsandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const (
	checkpointFenceKey    = "fusion.io/checkpoint-fence"
	checkpointMetadataKey = "fusion.io/checkpoint-metadata"
)

var _ sandbox.HibernatableProvider = (*Adapter)(nil)

// HibernationCapability reports whether memory checkpoint/restore is enabled
// for this Agent Sandbox adapter.
func (a *Adapter) HibernationCapability(_ context.Context, _ sandbox.Handle) sandbox.HibernationCapability {
	return sandbox.HibernationCapability{SupportsMemoryCheckpoint: a.supportsMemoryCheckpoint}
}

// Hibernate suspends the Sandbox and, when memory checkpointing is enabled,
// records a strict CheckpointMetadata fence annotation on the Sandbox CR.
func (a *Adapter) Hibernate(ctx context.Context, handle sandbox.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	if !a.supportsMemoryCheckpoint {
		return a.Stop(ctx, handle)
	}
	clearPublishedWorkspaceSource(a, handle.Properties["sandbox"])
	if err := a.validatePersonalLifecycle(ctx, handle); err != nil {
		return err
	}
	resourcePath := a.sandboxResourcePath(handle.Properties["sandbox"])
	var resource sandboxRead
	if err := a.get(ctx, resourcePath, &resource); err != nil {
		return fmt.Errorf("read Agent Sandbox before hibernate: %w", err)
	}
	if sandbox.LifecycleOperationVersion(ctx) != 0 {
		if err := checkResourceLifecycleVersion(ctx, resource.Metadata); err != nil {
			return err
		}
	}
	meta := a.checkpointMetadataForResource(resource)
	encoded, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("encode checkpoint metadata: %w", err)
	}
	patch := map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				checkpointFenceKey:    checkpointFence(meta),
				checkpointMetadataKey: string(encoded),
			},
		},
		"spec": map[string]any{"operatingMode": "Suspended"},
	}
	return a.patch(ctx, resourcePath, patch)
}

// Wake resumes a hibernated Sandbox after verifying checkpoint compatibility.
// Any fence or metadata mismatch returns sandbox.ErrCheckpointIncompatible so
// the caller can safely fall back to a cold Start while retaining the PVC.
func (a *Adapter) Wake(ctx context.Context, handle sandbox.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	if !a.supportsMemoryCheckpoint {
		return a.Start(ctx, handle)
	}
	resourcePath := a.sandboxResourcePath(handle.Properties["sandbox"])
	var resource sandboxRead
	if err := a.get(ctx, resourcePath, &resource); err != nil {
		return fmt.Errorf("read Agent Sandbox before wake: %w", err)
	}
	if sandbox.LifecycleOperationVersion(ctx) != 0 {
		if err := checkResourceLifecycleVersion(ctx, resource.Metadata); err != nil {
			return err
		}
	}
	if err := a.verifyCheckpointFence(resource); err != nil {
		return err
	}
	clearPublishedWorkspaceSource(a, handle.Properties["sandbox"])
	return a.patch(ctx, resourcePath, map[string]any{"spec": map[string]any{"operatingMode": "Running"}})
}

func (a *Adapter) verifyCheckpointFence(resource sandboxRead) error {
	rawMeta := resource.Metadata.Annotations[checkpointMetadataKey]
	fence := resource.Metadata.Annotations[checkpointFenceKey]
	if rawMeta == "" || fence == "" {
		return fmt.Errorf("%w: checkpoint fence annotation is absent", sandbox.ErrCheckpointIncompatible)
	}
	var stored sandbox.CheckpointMetadata
	if err := json.Unmarshal([]byte(rawMeta), &stored); err != nil {
		return fmt.Errorf("%w: invalid checkpoint metadata: %w", sandbox.ErrCheckpointIncompatible, err)
	}
	expected := a.expectedCheckpointMetadataForResource(resource)
	if err := stored.CompatibleWith(expected); err != nil {
		return err
	}
	if fence != checkpointFence(expected) {
		return fmt.Errorf("%w: checkpoint fence digest mismatch", sandbox.ErrCheckpointIncompatible)
	}
	return nil
}

func (a *Adapter) checkpointMetadataForResource(resource sandboxRead) sandbox.CheckpointMetadata {
	meta := a.expectedCheckpointMetadataForResource(resource)
	if meta.SHA256 == "" {
		meta.SHA256 = checkpointFence(meta)
	}
	return meta
}

func (a *Adapter) expectedCheckpointMetadataForResource(resource sandboxRead) sandbox.CheckpointMetadata {
	meta := sandbox.CheckpointMetadata{
		RunscVersion:    "unknown",
		NodeArch:        "unknown",
		CPUFeaturesHash: "unknown",
	}
	if a.checkpointExpectedMetadata != nil {
		meta = *a.checkpointExpectedMetadata
	}
	if img := runnerImageFromResource(resource); img != "" {
		meta.RunnerImageDigest = img
	}
	if meta.RunnerImageDigest == "" {
		meta.RunnerImageDigest = a.defaultImage
	}
	if resources, err := inspectDevelopmentResources(resource); err == nil {
		if cpuLimit, memLimit, limitErr := checkpointLimits(resources); limitErr == nil {
			meta.CPULimitMillis, meta.MemoryLimitMiB = cpuLimit, memLimit
		}
	}
	if meta.CPULimitMillis <= 0 {
		meta.CPULimitMillis = 2000
	}
	if meta.MemoryLimitMiB <= 0 {
		meta.MemoryLimitMiB = 4096
	}
	return meta
}

func runnerImageFromResource(resource sandboxRead) string {
	for _, container := range resource.Spec.PodTemplate.Spec.Containers {
		if container["name"] == "runner" {
			image, _ := container["image"].(string)
			return image
		}
	}
	return ""
}

func checkpointLimits(resources sandbox.ResourceRequirements) (int, int, error) {
	limits := maps.Clone(resources.Requests)
	if limits == nil {
		limits = map[string]string{}
	}
	for _, name := range []string{"cpu", "memory"} {
		if value := resources.Limits[name]; value != "" {
			limits[name] = value
		}
	}
	cpu, memory, err := sandbox.ConfirmedAllocation(sandbox.ResourceRequirements{Requests: limits})
	return int(cpu), int(memory), err
}

func checkpointFence(meta sandbox.CheckpointMetadata) string {
	payload, _ := json.Marshal(struct {
		RunscVersion      string `json:"runscVersion"`
		NodeArch          string `json:"nodeArch"`
		CPUFeaturesHash   string `json:"cpuFeaturesHash"`
		RunnerImageDigest string `json:"runnerImageDigest"`
		CPULimitMillis    int    `json:"cpuLimitMillis"`
		MemoryLimitMiB    int    `json:"memoryLimitMiB"`
	}{
		RunscVersion:      meta.RunscVersion,
		NodeArch:          meta.NodeArch,
		CPUFeaturesHash:   meta.CPUFeaturesHash,
		RunnerImageDigest: meta.RunnerImageDigest,
		CPULimitMillis:    meta.CPULimitMillis,
		MemoryLimitMiB:    meta.MemoryLimitMiB,
	})
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func checkpointAnnotationsCleared(annotations map[string]string) bool {
	return annotations[checkpointFenceKey] == "" && annotations[checkpointMetadataKey] == ""
}
