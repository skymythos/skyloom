package agentsandbox

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kuberest"
	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const lifecycleVersionKey = "fusion.io/lifecycle-operation-version"

var _ sandbox.LifecycleFencer = (*Adapter)(nil)

// FenceLifecycleOperation claims every resource that a lifecycle callback may
// mutate. Each claim uses Kubernetes CAS, including adoption of legacy objects.
func (a *Adapter) FenceLifecycleOperation(ctx context.Context, handle sandbox.Handle, pvcName, pvcUID string) error {
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	if sandbox.LifecycleOperationVersion(ctx) == 0 {
		return sandbox.ErrLifecycleSuperseded
	}
	name := handle.Properties["sandbox"]
	paths := []string{a.sandboxResourcePath(name), a.coreResourcePath("secrets", handle.Properties["secret"]), a.networkPolicyPath(name)}
	if handle.Properties["accessService"] == "true" || handle.PublicTaskID != "" {
		paths = append(paths, a.coreResourcePath("services", name))
	}
	for _, path := range paths {
		if err := a.claimLifecycleResource(ctx, path, handle.TaskID, string(handle.SpecDigest), ""); err != nil {
			return err
		}
	}
	return a.claimLifecycleResource(ctx, a.coreResourcePath("persistentvolumeclaims", pvcName), "", "", pvcUID)
}

func (a *Adapter) claimLifecycleResource(ctx context.Context, path, taskID, digest, uid string) error {
	for range 3 {
		if err := a.claimLifecycleResourceOnce(ctx, path, taskID, digest, uid); !isConflict(err) {
			return err
		}
	}
	return sandbox.ErrLifecycleSuperseded
}

func (a *Adapter) claimLifecycleResourceOnce(ctx context.Context, path, taskID, digest, uid string) error {
	var resource sandboxRead
	if err := a.get(ctx, path, &resource); err != nil {
		if isNotFound(err) {
			return nil
		}
		return err
	}
	metadata := resource.Metadata
	// A replaced PVC is never claimed. Runtime stop/recovery can still proceed;
	// the workspace workflow and DeleteOptions enforce the original UID.
	if uid != "" && metadata.UID != uid {
		return nil
	}
	if !a.ownsLifecycleResource(metadata, taskID, digest, uid) {
		return fmt.Errorf("%w: lifecycle resource ownership mismatch", sandbox.ErrLifecycleSuperseded)
	}
	current, err := resourceLifecycleVersion(metadata)
	if err != nil || current > sandbox.LifecycleOperationVersion(ctx) {
		return sandbox.ErrLifecycleSuperseded
	}
	if current == sandbox.LifecycleOperationVersion(ctx) {
		return nil
	}
	patch := map[string]any{"metadata": map[string]any{"uid": metadata.UID, "resourceVersion": metadata.ResourceVersion, "annotations": map[string]string{lifecycleVersionKey: strconv.FormatUint(sandbox.LifecycleOperationVersion(ctx), 10)}}}
	return a.rawPatch(ctx, path, patch)
}

func (a *Adapter) ownsLifecycleResource(metadata objectMetadata, taskID, digest, uid string) bool {
	if metadata.UID == "" || metadata.ResourceVersion == "" || metadata.Labels[managedByLabel] != "fusion" || metadata.Labels[installationIDLabel] != a.installationID {
		return false
	}
	return (taskID == "" || metadata.Labels[taskIDLabel] == taskID) &&
		(digest == "" || metadata.Annotations[kubeworkload.SpecDigestKey] == digest) && (uid == "" || metadata.UID == uid)
}

func (a *Adapter) validatePersonalLifecycle(ctx context.Context, handle sandbox.Handle) error {
	if sandbox.LifecycleOperationVersion(ctx) != 0 || len(handle.TaskID) < 4 || handle.TaskID[:4] != "dev-" {
		return nil
	}
	var resource sandboxRead
	if err := a.get(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), &resource); err != nil {
		return err
	}
	return checkResourceLifecycleVersion(ctx, resource.Metadata)
}

func (a *Adapter) fenceCreationResources(ctx context.Context, name, taskID, digest string) error {
	if sandbox.LifecycleOperationVersion(ctx) == 0 {
		return nil
	}
	paths := []string{a.sandboxResourcePath(name), a.coreResourcePath("secrets", name), a.coreResourcePath("services", name), a.networkPolicyPath(name)}
	for _, path := range paths {
		if err := a.claimLifecycleResource(ctx, path, taskID, digest, ""); err != nil {
			return err
		}
	}
	return nil
}

func resourceLifecycleVersion(metadata objectMetadata) (uint64, error) {
	value := metadata.Annotations[lifecycleVersionKey]
	if value == "" {
		return 0, nil
	}
	version, err := strconv.ParseUint(value, 10, 64)
	if err != nil || version == 0 {
		return 0, sandbox.ErrLifecycleSuperseded
	}
	return version, nil
}

func checkResourceLifecycleVersion(ctx context.Context, metadata objectMetadata) error {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return err
	}
	current, err := resourceLifecycleVersion(metadata)
	if err != nil || current != sandbox.LifecycleOperationVersion(ctx) {
		return sandbox.ErrLifecycleSuperseded
	}
	return nil
}

func (a *Adapter) lifecycleMetadata(ctx context.Context, path string) (objectMetadata, error) {
	var resource sandboxRead
	if err := a.get(ctx, path, &resource); err != nil {
		return objectMetadata{}, err
	}
	if err := checkResourceLifecycleVersion(ctx, resource.Metadata); err != nil {
		return objectMetadata{}, err
	}
	if resource.Metadata.UID == "" || resource.Metadata.ResourceVersion == "" {
		return objectMetadata{}, sandbox.ErrLifecycleSuperseded
	}
	return resource.Metadata, nil
}

func (a *Adapter) fencedPatch(ctx context.Context, path string, object any) error {
	metadata, err := a.lifecycleMetadata(ctx, path)
	if err != nil {
		return err
	}
	patch, ok := object.(map[string]any)
	if !ok {
		return sandbox.ErrLifecycleSuperseded
	}
	// Preserve the caller's earlier CAS snapshot when one exists. A newer read
	// must not make a stale image or operating-mode decision appear current.
	fields := map[string]any{}
	switch existing := patch["metadata"].(type) {
	case map[string]any:
		fields = existing
	case map[string]string:
		for key, value := range existing {
			fields[key] = value
		}
	case nil:
	default:
		return sandbox.ErrLifecycleSuperseded
	}
	if fields["resourceVersion"] == nil {
		fields["resourceVersion"] = metadata.ResourceVersion
	}
	fields["uid"] = metadata.UID
	patch["metadata"] = fields
	return a.rawPatch(ctx, path, patch)
}

func (a *Adapter) fencedDelete(ctx context.Context, path string) error {
	metadata, err := a.lifecycleMetadata(ctx, path)
	if err != nil {
		return err
	}
	return a.deleteWithPreconditions(ctx, path, metadata.UID, metadata.ResourceVersion)
}

func stampLifecycleObject(ctx context.Context, object any) {
	version := sandbox.LifecycleOperationVersion(ctx)
	if version == 0 {
		return
	}
	value, ok := object.(map[string]any)
	if !ok {
		return
	}
	metadata, ok := value["metadata"].(map[string]any)
	if !ok {
		return
	}
	annotations := map[string]string{lifecycleVersionKey: strconv.FormatUint(version, 10)}
	if existing, ok := metadata["annotations"].(map[string]string); ok {
		maps.Copy(annotations, existing)
	}
	annotations[lifecycleVersionKey] = strconv.FormatUint(version, 10)
	metadata["annotations"] = annotations
}

// RetireRuntime suspends the Agent Sandbox and waits for its controller-owned
// backing Pod to finish or disappear.
func (a *Adapter) RetireRuntime(ctx context.Context, handle sandbox.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		return errors.New("runtime retirement requires a context deadline")
	}
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	resourcePath := a.sandboxResourcePath(handle.Properties["sandbox"])
	var resource sandboxRead
	if err := a.get(ctx, resourcePath, &resource); err != nil {
		if isNotFound(err) {
			return a.waitForMissingRuntime(ctx, handle)
		}
		return fmt.Errorf("read Agent Sandbox before runtime retirement: %w", err)
	}
	if err := checkResourceLifecycleVersion(ctx, resource.Metadata); err != nil {
		return err
	}
	if !a.ownsRuntimeRetirement(resource, handle) {
		return errors.New("agent Sandbox runtime retirement ownership fence mismatch")
	}
	if err := a.patch(ctx, resourcePath, map[string]any{"metadata": map[string]string{"resourceVersion": resource.Metadata.ResourceVersion}, "spec": map[string]any{"operatingMode": "Suspended"}}); err != nil {
		return fmt.Errorf("suspend Agent Sandbox for runtime retirement: %w", err)
	}
	clearPublishedWorkspaceSource(a, handle.Properties["sandbox"])
	return a.pollRuntimeRetirement(ctx, resource.Metadata.UID, handle)
}

func (a *Adapter) pollRuntimeRetirement(ctx context.Context, uid string, handle sandbox.Handle) error {
	ticker := time.NewTicker(runtimeRetirementPollInterval)
	defer ticker.Stop()
	for {
		retired, err := a.runtimeRetired(ctx, uid, handle)
		if err != nil {
			return err
		}
		if retired {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (a *Adapter) waitForMissingRuntime(ctx context.Context, handle sandbox.Handle) error {
	ticker := time.NewTicker(runtimeRetirementPollInterval)
	defer ticker.Stop()
	for {
		retired, err := a.missingRuntimeRetired(ctx, handle)
		if err != nil {
			return err
		}
		if retired {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (a *Adapter) ownsRuntimeRetirement(resource sandboxRead, handle sandbox.Handle) bool {
	return resource.Metadata.Name == handle.Properties["sandbox"] && resource.Metadata.UID != "" && resource.Metadata.ResourceVersion != "" &&
		resource.Metadata.Labels[managedByLabel] == "fusion" && resource.Metadata.Labels[installationIDLabel] == a.installationID && resource.Metadata.Labels[taskIDLabel] == handle.TaskID &&
		(handle.SpecDigest == "" || resource.Metadata.Annotations[kubeworkload.SpecDigestKey] == string(handle.SpecDigest))
}

func (a *Adapter) runtimeRetired(ctx context.Context, sandboxUID string, handle sandbox.Handle) (bool, error) {
	pods, err := a.runtimePods(ctx, handle)
	if err != nil {
		return false, err
	}
	for _, pod := range pods.Items {
		if kuberest.ControllerOwnsPod(pod, sandboxUID) && !kuberest.TerminalPodPhase(pod.Status.Phase) {
			return false, nil
		}
	}
	return true, nil
}

func (a *Adapter) missingRuntimeRetired(ctx context.Context, handle sandbox.Handle) (bool, error) {
	pods, err := a.runtimePods(ctx, handle)
	if err != nil {
		return false, err
	}
	for _, pod := range pods.Items {
		if !kuberest.TerminalPodPhase(pod.Status.Phase) {
			return false, nil
		}
	}
	return true, nil
}

func (a *Adapter) runtimePods(ctx context.Context, handle sandbox.Handle) (kuberest.PodList, error) {
	selector := managedByLabel + "=fusion," + installationIDLabel + "=" + a.installationID + "," + taskIDLabel + "=" + handle.TaskID
	var pods kuberest.PodList
	if err := a.get(ctx, a.coreResourcePath("pods")+"?labelSelector="+url.QueryEscape(selector), &pods); err != nil {
		return kuberest.PodList{}, fmt.Errorf("list Agent Sandbox Pods during runtime retirement: %w", err)
	}
	return pods, nil
}

// Start resumes an Agent Sandbox previously suspended through Stop.
func (a *Adapter) Start(ctx context.Context, handle sandbox.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	if err := a.removeTerminalDevelopmentPod(ctx, handle); err != nil {
		return err
	}
	clearPublishedWorkspaceSource(a, handle.Properties["sandbox"])
	patch := map[string]any{"spec": map[string]any{"operatingMode": "Running"}}
	if a.supportsMemoryCheckpoint {
		patch["metadata"] = map[string]any{"annotations": map[string]any{checkpointFenceKey: nil, checkpointMetadataKey: nil}}
	}
	return a.patch(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), patch)
}

func (a *Adapter) removeTerminalDevelopmentPod(ctx context.Context, handle sandbox.Handle) error {
	if !strings.HasPrefix(handle.TaskID, "dev-") {
		return nil
	}
	var resource sandboxRead
	if err := a.get(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), &resource); err != nil {
		return fmt.Errorf("read Development Environment Sandbox before resume: %w", err)
	}
	if err := checkResourceLifecycleVersion(ctx, resource.Metadata); err != nil {
		return err
	}
	if !kuberest.TerminalPhase(kuberest.Phase(resource.Status.Conditions)) || !a.isPersonalDevelopmentSandbox(resource, handle) {
		return nil
	}
	pod, err := a.findTerminalDevelopmentPod(ctx, resource.Metadata.UID, handle)
	if err != nil || pod == nil {
		return err
	}
	if err = a.deleteWithPreconditions(ctx, a.coreResourcePath("pods", pod.Metadata.Name), pod.Metadata.UID, pod.Metadata.ResourceVersion); err != nil && !isNotFound(err) {
		return fmt.Errorf("delete terminal Development Environment Sandbox Pod: %w", err)
	}
	return nil
}

func (a *Adapter) findTerminalDevelopmentPod(ctx context.Context, sandboxUID string, handle sandbox.Handle) (*kuberest.PodRead, error) {
	selector := managedByLabel + "=fusion," + installationIDLabel + "=" + a.installationID + "," + taskIDLabel + "=" + handle.TaskID
	var pods kuberest.PodList
	if err := a.get(ctx, a.coreResourcePath("pods")+"?labelSelector="+url.QueryEscape(selector), &pods); err != nil {
		return nil, fmt.Errorf("list terminal Development Environment Sandbox Pod: %w", err)
	}
	return pods.TerminalControllerPod(sandboxUID, a.installationID, handle.TaskID)
}

func (a *Adapter) isPersonalDevelopmentSandbox(resource sandboxRead, handle sandbox.Handle) bool {
	labels := resource.Metadata.Labels
	return resource.Metadata.Name == handle.Properties["sandbox"] && resource.Metadata.UID != "" &&
		labels[managedByLabel] == "fusion" && labels[installationIDLabel] == a.installationID &&
		labels[taskIDLabel] == handle.TaskID && strings.TrimSpace(labels["fusion.io/user-id"]) != ""
}

// ExecutionStopped 复用 Pod 退出核对；CR 删除受理不代表旧 Pod 已停止写入。
func (a *Adapter) ExecutionStopped(ctx context.Context, handle sandbox.Handle) (bool, error) {
	if err := a.validateHandle(handle); err != nil {
		return false, err
	}
	return a.missingRuntimeRetired(ctx, handle)
}
