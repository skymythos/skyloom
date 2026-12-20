package agentsandbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const developmentResourceFenceKey = "fusion.io/development-resource-fence"

var _ sandbox.DevelopmentResourceResizer = (*Adapter)(nil)

// InspectDevelopmentResources 读取个人开发机 runner 的实际资源；运行中也可供升配计划使用。
func (a *Adapter) InspectDevelopmentResources(ctx context.Context, handle sandbox.Handle) (sandbox.DevelopmentResourceSnapshot, error) {
	if err := a.validateHandle(handle); err != nil {
		return sandbox.DevelopmentResourceSnapshot{}, err
	}
	var resource sandboxRead
	if err := a.get(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), &resource); err != nil {
		return sandbox.DevelopmentResourceSnapshot{}, err
	}
	if !a.developmentResourceIdentityMatches(resource, handle, resource.Metadata.UID) || resource.Metadata.ResourceVersion == "" {
		return sandbox.DevelopmentResourceSnapshot{}, errors.New("development resource inspection fence mismatch")
	}
	if sandbox.LifecycleOperationVersion(ctx) != 0 {
		if err := checkResourceLifecycleVersion(ctx, resource.Metadata); err != nil {
			return sandbox.DevelopmentResourceSnapshot{}, err
		}
	}
	workspace, err := a.developmentResourceWorkspace(ctx, resource)
	if err != nil {
		return sandbox.DevelopmentResourceSnapshot{}, err
	}
	runtime, err := inspectRuntimeProjection(resource)
	if err != nil {
		return sandbox.DevelopmentResourceSnapshot{}, err
	}
	resources, err := inspectDevelopmentResources(resource)
	if err != nil {
		return sandbox.DevelopmentResourceSnapshot{}, err
	}
	return sandbox.DevelopmentResourceSnapshot{Resources: resources, ResourceUID: resource.Metadata.UID, ResourceVersion: resource.Metadata.ResourceVersion, WorkspaceReference: workspace.Reference, WorkspaceIdentity: workspace.Identity, Runtime: runtime}, nil
}

// ResizeDevelopmentResources 只允许有实际增量的 CPU/MEM 升配；写入保持 CR、PodTemplate
// 中除 runner resources 外的字段以及持久卷身份不变。响应不确定时读回目标栅栏。
func (a *Adapter) ResizeDevelopmentResources(ctx context.Context, handle sandbox.Handle, from sandbox.DevelopmentResourceSnapshot, target sandbox.ResourceRequirements) error {
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	if !validDevelopmentResourceSnapshot(handle, from) {
		return errors.New("invalid development resource snapshot")
	}
	if err := validateDevelopmentResourceIncrease(from.Resources, target); err != nil {
		return err
	}
	resource, current, err := a.loadDevelopmentResizeSource(ctx, handle, from)
	if err != nil {
		return err
	}
	fence := developmentResourceFence(from, target)
	if sameDevelopmentResources(current, target) {
		if resource.Metadata.Annotations[developmentResourceFenceKey] == fence && checkpointAnnotationsCleared(resource.Metadata.Annotations) {
			return nil
		}
		return errors.New("development resource target is missing its resize fence")
	}
	if !sameDevelopmentResources(current, from.Resources) {
		return errors.New("development resources do not match resize journal")
	}
	containers, err := projectDevelopmentResources(resource.Spec.PodTemplate.Spec.Containers, target)
	if err != nil {
		return err
	}
	path := a.sandboxResourcePath(handle.Properties["sandbox"])
	patch := map[string]any{
		"metadata": map[string]any{"resourceVersion": resource.Metadata.ResourceVersion, "annotations": map[string]any{developmentResourceFenceKey: fence, checkpointFenceKey: nil, checkpointMetadataKey: nil}},
		"spec":     map[string]any{"podTemplate": map[string]any{"spec": map[string]any{"containers": containers}}},
	}
	patchErr := a.patch(ctx, path, patch)
	return a.readbackDevelopmentResources(ctx, path, handle, from, resource, containers, target, fence, patchErr)
}

func validDevelopmentResourceSnapshot(handle sandbox.Handle, from sandbox.DevelopmentResourceSnapshot) bool {
	return strings.HasPrefix(handle.TaskID, "dev-") && from.ResourceUID != "" && from.ResourceVersion != "" &&
		from.WorkspaceReference != "" && from.WorkspaceIdentity != "" && runtimeImagesPinned(from.Runtime) &&
		from.Runtime.ResourceUID == from.ResourceUID && from.Runtime.ResourceVersion == from.ResourceVersion
}

func (a *Adapter) loadDevelopmentResizeSource(ctx context.Context, handle sandbox.Handle, from sandbox.DevelopmentResourceSnapshot) (sandboxRead, sandbox.ResourceRequirements, error) {
	path := a.sandboxResourcePath(handle.Properties["sandbox"])
	var resource sandboxRead
	if err := a.get(ctx, path, &resource); err != nil {
		return sandboxRead{}, sandbox.ResourceRequirements{}, err
	}
	if err := checkResourceLifecycleVersion(ctx, resource.Metadata); err != nil {
		return sandboxRead{}, sandbox.ResourceRequirements{}, err
	}
	if !a.developmentResourceIdentityMatches(resource, handle, from.ResourceUID) || !strings.EqualFold(resource.Spec.OperatingMode, "Suspended") {
		return sandboxRead{}, sandbox.ResourceRequirements{}, errors.New("development resource resize fence mismatch")
	}
	if err := a.requireDevelopmentPodAbsent(ctx, handle); err != nil {
		return sandboxRead{}, sandbox.ResourceRequirements{}, err
	}
	if err := a.verifyDevelopmentResizeProjection(ctx, resource, from); err != nil {
		return sandboxRead{}, sandbox.ResourceRequirements{}, err
	}
	current, err := inspectDevelopmentResources(resource)
	return resource, current, err
}

func (a *Adapter) verifyDevelopmentResizeProjection(ctx context.Context, resource sandboxRead, from sandbox.DevelopmentResourceSnapshot) error {
	workspace, err := a.developmentResourceWorkspace(ctx, resource)
	if err != nil {
		return err
	}
	if workspace.Reference != from.WorkspaceReference || workspace.Identity != from.WorkspaceIdentity {
		return errors.New("development workspace PVC identity changed")
	}
	runtime, err := inspectRuntimeProjection(resource)
	if err != nil {
		return err
	}
	if !sameDevelopmentRuntimeIdentity(runtime, from.Runtime) {
		return errors.New("development runtime changed after resource inspection")
	}
	return nil
}

func (a *Adapter) developmentResourceIdentityMatches(resource sandboxRead, handle sandbox.Handle, uid string) bool {
	return a.isPersonalDevelopmentSandbox(resource, handle) && resource.Metadata.UID == uid &&
		resource.Metadata.Annotations[kubeworkload.SpecDigestKey] == string(handle.SpecDigest)
}

func (a *Adapter) developmentResourceWorkspace(ctx context.Context, resource sandboxRead) (sandbox.PersistentWorkspaceStatus, error) {
	claims := map[string]string{}
	for _, volume := range resource.Spec.PodTemplate.Spec.Volumes {
		name, _ := volume["name"].(string)
		if name != "workspace" && name != "home" {
			continue
		}
		claim, ok := volume["persistentVolumeClaim"].(map[string]any)
		if !ok {
			return sandbox.PersistentWorkspaceStatus{}, errors.New("development workspace is not backed by a PVC")
		}
		claims[name], _ = claim["claimName"].(string)
	}
	if claims["workspace"] == "" {
		return sandbox.PersistentWorkspaceStatus{}, errors.New("development workspace PVC projection is incomplete")
	}
	if homeClaim, hasHome := claims["home"]; hasHome {
		if claims["workspace"] != homeClaim {
			return sandbox.PersistentWorkspaceStatus{}, errors.New("development workspace PVC projection is incomplete")
		}
	} else if !runnerMountsSharedWorkspacePVC(resource.Spec.PodTemplate.Spec.Containers) {
		return sandbox.PersistentWorkspaceStatus{}, errors.New("development workspace PVC projection is incomplete")
	}
	status, err := a.GetPersistentWorkspace(ctx, claims["workspace"])
	if err != nil {
		return sandbox.PersistentWorkspaceStatus{}, fmt.Errorf("verify development workspace PVC: %w", err)
	}
	if status.Reference != claims["workspace"] || status.Identity == "" {
		return sandbox.PersistentWorkspaceStatus{}, errors.New("development workspace PVC identity is unavailable")
	}
	return status, nil
}

func runnerMountsSharedWorkspacePVC(containers []map[string]any) bool {
	for _, container := range containers {
		if container["name"] == "runner" {
			return hasSharedWorkspaceVolumeMounts(container["volumeMounts"])
		}
	}
	return false
}

func hasSharedWorkspaceVolumeMounts(raw any) bool {
	var sawWorkspace, sawHome bool
	for _, mount := range normalizeVolumeMounts(raw) {
		if mount["name"] != "workspace" {
			continue
		}
		switch mount["mountPath"] {
		case "/workspace":
			sawWorkspace = true
		case "/home/fusion":
			sawHome = true
		}
	}
	return sawWorkspace && sawHome
}

func normalizeVolumeMounts(raw any) []map[string]any {
	switch mounts := raw.(type) {
	case []map[string]any:
		return mounts
	case []any:
		out := make([]map[string]any, 0, len(mounts))
		for _, item := range mounts {
			if mount, ok := item.(map[string]any); ok {
				out = append(out, mount)
			}
		}
		return out
	default:
		return nil
	}
}

func sameDevelopmentRuntimeIdentity(left, right sandbox.DevelopmentRuntimeImages) bool {
	return left.RunnerImage == right.RunnerImage && left.HomeInitImage == right.HomeInitImage && left.RuntimeIsolationRevision == right.RuntimeIsolationRevision
}

func inspectDevelopmentResources(resource sandboxRead) (sandbox.ResourceRequirements, error) {
	var result sandbox.ResourceRequirements
	count := 0
	for _, container := range resource.Spec.PodTemplate.Spec.Containers {
		if container["name"] != "runner" {
			continue
		}
		count++
		encoded, err := json.Marshal(container["resources"])
		if err != nil || json.Unmarshal(encoded, &result) != nil {
			return sandbox.ResourceRequirements{}, errors.New("development runner resources are invalid")
		}
	}
	if count != 1 || validateDevelopmentResourceQuantity(result) != nil {
		return sandbox.ResourceRequirements{}, errors.New("development runner resources are incomplete")
	}
	return result, nil
}

func validateDevelopmentResourceQuantity(resources sandbox.ResourceRequirements) error {
	requestCPU, requestMemory, err := sandbox.ConfirmedAllocation(resources)
	if err != nil {
		return err
	}
	limitCPU, limitMemory, err := sandbox.ConfirmedAllocation(sandbox.ResourceRequirements{Requests: resources.Limits})
	if err != nil {
		return err
	}
	if requestCPU > limitCPU || requestMemory > limitMemory {
		return errors.New("development requests exceed limits")
	}
	return nil
}

func validateDevelopmentResourceIncrease(from, target sandbox.ResourceRequirements) error {
	if err := validateDevelopmentResourceQuantity(from); err != nil {
		return err
	}
	if err := validateDevelopmentResourceQuantity(target); err != nil {
		return err
	}
	if !sameNonComputeResources(from, target) {
		return errors.New("development non-CPU/MEM resources must remain unchanged")
	}
	base := developmentResourceAmounts(from)
	next := developmentResourceAmounts(target)
	if next.requestCPU < base.requestCPU || next.requestMemory < base.requestMemory || next.limitCPU < base.limitCPU || next.limitMemory < base.limitMemory || next.requestCPU == base.requestCPU && next.requestMemory == base.requestMemory {
		return errors.New("development resources must increase CPU or memory requests without decreasing any resource")
	}
	return nil
}

func sameDevelopmentResources(left, right sandbox.ResourceRequirements) bool {
	if validateDevelopmentResourceQuantity(left) != nil || validateDevelopmentResourceQuantity(right) != nil {
		return false
	}
	return developmentResourceAmounts(left) == developmentResourceAmounts(right) && sameNonComputeResources(left, right)
}

type resourceAmounts struct{ requestCPU, requestMemory, limitCPU, limitMemory int64 }

func developmentResourceAmounts(resources sandbox.ResourceRequirements) resourceAmounts {
	requestCPU, requestMemory, _ := sandbox.ConfirmedAllocation(resources)
	limitCPU, limitMemory, _ := sandbox.ConfirmedAllocation(sandbox.ResourceRequirements{Requests: resources.Limits})
	return resourceAmounts{requestCPU, requestMemory, limitCPU, limitMemory}
}

func sameNonComputeResources(left, right sandbox.ResourceRequirements) bool {
	return sameNonComputeMap(left.Requests, right.Requests) && sameNonComputeMap(left.Limits, right.Limits)
}

func sameNonComputeMap(left, right map[string]string) bool {
	for name, value := range left {
		if name != "cpu" && name != "memory" && right[name] != value {
			return false
		}
	}
	for name, value := range right {
		if name != "cpu" && name != "memory" && left[name] != value {
			return false
		}
	}
	return true
}

func projectDevelopmentResources(containers []map[string]any, target sandbox.ResourceRequirements) ([]map[string]any, error) {
	encoded, err := json.Marshal(containers)
	if err != nil {
		return nil, err
	}
	var projected []map[string]any
	if err := json.Unmarshal(encoded, &projected); err != nil {
		return nil, err
	}
	for _, container := range projected {
		if container["name"] == "runner" {
			container["resources"] = map[string]any{"requests": target.Requests, "limits": target.Limits}
		}
	}
	return projected, nil
}

func developmentResourceFence(from sandbox.DevelopmentResourceSnapshot, target sandbox.ResourceRequirements) string {
	payload, _ := json.Marshal(struct {
		From   sandbox.DevelopmentResourceSnapshot `json:"from"`
		Target sandbox.ResourceRequirements        `json:"target"`
	}{From: from, Target: target})
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (a *Adapter) readbackDevelopmentResources(ctx context.Context, path string, handle sandbox.Handle, from sandbox.DevelopmentResourceSnapshot, before sandboxRead, containers []map[string]any, target sandbox.ResourceRequirements, fence string, patchErr error) error {
	readbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runtimeUpgradeReadbackTimeout)
	defer cancel()
	var observed sandboxRead
	if err := a.get(readbackCtx, path, &observed); err != nil {
		return errors.Join(patchErr, errors.New("development resource resize result is ambiguous"))
	}
	if err := checkResourceLifecycleVersion(readbackCtx, observed.Metadata); err != nil {
		return errors.Join(patchErr, err)
	}
	workspace, err := a.developmentResourceWorkspace(readbackCtx, observed)
	if err != nil {
		return errors.Join(patchErr, err)
	}
	if workspace.Reference != from.WorkspaceReference || workspace.Identity != from.WorkspaceIdentity || !a.resourceResizeReadbackMatches(observed, handle, from, before, containers, target, fence) {
		return errors.Join(patchErr, errors.New("development resource resize did not apply cleanly"))
	}
	return nil
}

func (a *Adapter) resourceResizeReadbackMatches(observed sandboxRead, handle sandbox.Handle, from sandbox.DevelopmentResourceSnapshot, before sandboxRead, containers []map[string]any, target sandbox.ResourceRequirements, fence string) bool {
	if !a.developmentResourceIdentityMatches(observed, handle, from.ResourceUID) || !strings.EqualFold(observed.Spec.OperatingMode, "Suspended") || observed.Metadata.Annotations[developmentResourceFenceKey] != fence || !checkpointAnnotationsCleared(observed.Metadata.Annotations) {
		return false
	}
	runtime, err := inspectRuntimeProjection(observed)
	if err != nil || !sameDevelopmentRuntimeIdentity(runtime, from.Runtime) {
		return false
	}
	actual, err := inspectDevelopmentResources(observed)
	if err != nil || !sameDevelopmentResources(actual, target) {
		return false
	}
	return sameContainersExceptRunnerResources(observed.Spec.PodTemplate.Spec.Containers, containers) && sameResourceProjection(observed.Spec.PodTemplate.Spec.InitContainers, before.Spec.PodTemplate.Spec.InitContainers) && sameResourceProjection(observed.Spec.PodTemplate.Spec.Volumes, before.Spec.PodTemplate.Spec.Volumes)
}

func sameContainersExceptRunnerResources(left, right []map[string]any) bool {
	strip := func(value []map[string]any) ([]map[string]any, error) {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		var cloned []map[string]any
		if err := json.Unmarshal(encoded, &cloned); err != nil {
			return nil, err
		}
		for _, container := range cloned {
			if container["name"] == "runner" {
				delete(container, "resources")
			}
		}
		return cloned, nil
	}
	leftBody, leftErr := strip(left)
	rightBody, rightErr := strip(right)
	return leftErr == nil && rightErr == nil && sameResourceProjection(leftBody, rightBody)
}

func sameResourceProjection(left, right any) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}
