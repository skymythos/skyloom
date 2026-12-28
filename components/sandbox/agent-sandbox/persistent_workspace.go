package agentsandbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kuberest"
	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// EnsurePersistentWorkspace 通过标准 PVC 分配或复用持久工作区，存储供应由集群负责。
// 未指定引用时沿用既有命名，以便升级继续复用用户原来的卷。
func (a *Adapter) EnsurePersistentWorkspace(ctx context.Context, workspace sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	if workspace.Reference == "" {
		if strings.TrimSpace(workspace.BootstrapOwnerID) == "" || strings.TrimSpace(workspace.BootstrapEnvironmentID) == "" {
			return sandbox.PersistentWorkspaceStatus{}, errors.New("persistent workspace allocation requires owner and environment identity")
		}
		workspace.Reference = "dev-pvc-" + workspace.BootstrapEnvironmentID
	}
	if err := validateWorkspaceReference(workspace.Reference); err != nil {
		return sandbox.PersistentWorkspaceStatus{}, err
	}
	return a.ensureWorkspace(ctx, workspace)
}

// GetPersistentWorkspace 只观察本安装管理的 PVC，返回不透明引用和不可替换的数据身份。
// Pending 卷允许首次挂载以支持 WaitForFirstConsumer；恢复必须等待 Ready。
func (a *Adapter) GetPersistentWorkspace(ctx context.Context, reference string) (sandbox.PersistentWorkspaceStatus, error) {
	if err := validateWorkspaceReference(reference); err != nil {
		return sandbox.PersistentWorkspaceStatus{}, err
	}
	var claim persistentVolumeClaimRead
	if err := a.get(ctx, a.coreResourcePath("persistentvolumeclaims", reference), &claim); err != nil {
		return sandbox.PersistentWorkspaceStatus{}, err
	}
	if claim.Metadata.Name != reference || claim.Metadata.Labels[managedByLabel] != "fusion" || claim.Metadata.Labels[installationIDLabel] != a.installationID {
		return sandbox.PersistentWorkspaceStatus{}, errors.New("persistent workspace PVC does not belong to this Agent Sandbox installation")
	}
	if claim.Metadata.DeletionTimestamp != nil || claim.Status.Phase == "Lost" {
		return sandbox.PersistentWorkspaceStatus{}, errors.New("persistent workspace PVC is unavailable")
	}
	sizeGiB, err := kuberest.StorageRequestGiB(claim.Spec.Resources.Requests["storage"])
	if err != nil {
		return sandbox.PersistentWorkspaceStatus{}, fmt.Errorf("persistent workspace PVC storage request: %w", err)
	}
	if strings.TrimSpace(claim.Metadata.UID) == "" {
		return sandbox.PersistentWorkspaceStatus{}, errors.New("persistent workspace PVC has no Kubernetes UID")
	}
	return sandbox.PersistentWorkspaceStatus{Bootstrap: a.workspaceBootstrap(ctx, claim.Metadata), Reference: reference, Identity: claim.Metadata.UID, Ready: claim.Status.Phase == "Bound", SizeGiB: sizeGiB, StorageProfile: claim.Spec.StorageClassName}, nil
}

// DeletePersistentWorkspace 只用于已确认的显式数据清理，Stop 和运行实例 Delete 不调用它。
// UID 与 resourceVersion 的前置条件保护同名的新 PVC。
func (a *Adapter) DeletePersistentWorkspace(ctx context.Context, reference, identity string) error {
	if err := validateWorkspaceReference(reference); err != nil {
		return err
	}
	resourcePath := a.coreResourcePath("persistentvolumeclaims", reference)
	var resource persistentVolumeClaimRead
	if err := a.get(ctx, resourcePath, &resource); err != nil {
		return err
	}
	if strings.TrimSpace(identity) == "" || resource.Metadata.UID != identity || resource.Metadata.Labels[managedByLabel] != "fusion" || resource.Metadata.Labels[installationIDLabel] != a.installationID {
		return errors.New("persistent workspace PVC Kubernetes UID does not match delete precondition")
	}
	if err := checkResourceLifecycleVersion(ctx, resource.Metadata); err != nil {
		return err
	}
	return a.deleteWithPreconditions(ctx, resourcePath, identity, resource.Metadata.ResourceVersion)
}

func (a *Adapter) readPersistentWorkspaceMount(ctx context.Context, workspace sandbox.PersistentWorkspace) (sourceClaim, error) {
	var claim sourceClaim
	if err := validateWorkspaceReference(workspace.Reference); err != nil {
		return claim, err
	}
	if err := a.get(ctx, a.coreResourcePath("persistentvolumeclaims", workspace.Reference), &claim); err != nil {
		return claim, err
	}
	if !a.persistentWorkspaceMountMatches(claim.Metadata.objectMetadata, workspace) || claim.Status.Phase == "Lost" {
		return claim, errors.New("persistent workspace mount identity mismatch")
	}
	return claim, nil
}

func (a *Adapter) persistentWorkspaceMountMatches(metadata objectMetadata, workspace sandbox.PersistentWorkspace) bool {
	return metadata.Name == workspace.Reference && metadata.UID != "" && metadata.Labels[managedByLabel] == "fusion" &&
		metadata.Labels[installationIDLabel] == a.installationID && metadata.DeletionTimestamp == nil &&
		(workspace.Identity == "" || metadata.UID == workspace.Identity)
}

func validateWorkspaceReference(reference string) error {
	if !kuberest.ValidDNSLabel(reference) {
		return errors.New("persistent workspace claim name must be a DNS label")
	}
	return nil
}

// Bind records control-plane identities in CR metadata for restart recovery.
func (a *Adapter) Bind(ctx context.Context, handle sandbox.Handle, publicTaskID, workspaceID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	clearPublishedWorkspaceSource(a, handle.Properties["sandbox"])
	if strings.TrimSpace(publicTaskID) == "" || strings.TrimSpace(workspaceID) == "" {
		return errors.New("public task ID and workspace ID are required")
	}
	return a.patch(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), map[string]any{"metadata": map[string]any{"annotations": map[string]string{publicTaskIDKey: publicTaskID, workspaceIDKey: workspaceID}}})
}

// Stop suspends the Agent Sandbox while retaining its immutable spec and
// persistent workspace state.
func (a *Adapter) Stop(ctx context.Context, handle sandbox.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	if err := a.validatePersonalLifecycle(ctx, handle); err != nil {
		return err
	}
	clearPublishedWorkspaceSource(a, handle.Properties["sandbox"])
	return a.patch(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), map[string]any{"spec": map[string]any{"operatingMode": "Suspended"}})
}

// Delete removes the CR before its task Secret.
func (a *Adapter) Delete(ctx context.Context, handle sandbox.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	clearPublishedWorkspaceSource(a, handle.Properties["sandbox"])
	if err := a.validatePersonalLifecycle(ctx, handle); err != nil {
		return err
	}
	if err := a.deleteOptionalResource(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), "delete Agent Sandbox"); err != nil {
		return err
	}
	if err := a.deleteOptionalResource(ctx, a.coreResourcePath("secrets", handle.Properties["secret"]), "delete task Secret"); err != nil {
		return err
	}
	if handle.Properties["accessService"] == "true" || strings.HasPrefix(handle.PublicTaskID, "development:") {
		if err := a.deleteOptionalResource(ctx, a.coreResourcePath("services", handle.Properties["sandbox"]), "delete Sandbox access Service"); err != nil {
			return err
		}
	}
	return a.deleteOptionalResource(ctx, a.networkPolicyPath(handle.Properties["sandbox"]), "delete task NetworkPolicy")
}

func (a *Adapter) deleteOptionalResource(ctx context.Context, path, op string) error {
	if err := a.delete(ctx, path); err != nil && !isNotFound(err) {
		return fmt.Errorf("%s: %w", op, err)
	}
	return nil
}

func (a *Adapter) ensureNetworkPolicy(ctx context.Context, name string, task kubeworkload.PodTask, specDigest string) error {
	identity, err := kubeworkload.TaskIdentity(task.ID)
	if err != nil {
		return err
	}
	labels := kubeworkload.TaskLabels(task.Labels, identity, a.installationID)
	object := kubeworkload.NetworkPolicyObject(name, labels, task.Network, task.AccessPorts...)
	object["metadata"].(map[string]any)["annotations"] = map[string]string{kubeworkload.SpecDigestKey: specDigest}
	if err := a.post(ctx, a.networkPolicyPath(), object); err != nil {
		if !isConflict(err) || a.verifyExisting(ctx, a.networkPolicyPath(name), specDigest) != nil {
			return fmt.Errorf("enforce task NetworkIntent: %w", err)
		}
	}
	return nil
}

func (a *Adapter) networkPolicyPath(parts ...string) string {
	segments := append([]string{"apis", "networking.k8s.io", "v1", "namespaces", a.namespace, "networkpolicies"}, parts...)
	return "/" + path.Join(segments...)
}

// SealSecrets removes the task-private Secret once the runner is ready.
func (a *Adapter) SealSecrets(ctx context.Context, handle sandbox.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	if err := a.delete(ctx, a.coreResourcePath("secrets", handle.Properties["secret"])); err != nil && !isNotFound(err) {
		return fmt.Errorf("seal task Secret: %w", err)
	}
	return nil
}

// MarkRetention records the observed terminal time and immutable cleanup deadline.
func (a *Adapter) MarkRetention(ctx context.Context, handle sandbox.Handle, terminalAt, retainUntil time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	if terminalAt.IsZero() || !retainUntil.After(terminalAt) {
		return errors.New("terminal time and later retention deadline are required")
	}
	annotations := map[string]string{
		terminalAtKey:  terminalAt.UTC().Format(time.RFC3339),
		retainUntilKey: retainUntil.UTC().Format(time.RFC3339),
	}
	return a.patch(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), map[string]any{"metadata": map[string]any{"annotations": annotations}})
}

// Get maps Agent Sandbox conditions to the provider-neutral status contract.
func (a *Adapter) Get(ctx context.Context, handle sandbox.Handle) (sandbox.Status, error) {
	if err := ctx.Err(); err != nil {
		return sandbox.Status{}, err
	}
	if err := a.validateHandle(handle); err != nil {
		return sandbox.Status{}, err
	}
	var resource sandboxRead
	if err := a.get(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), &resource); err != nil {
		return sandbox.Status{}, fmt.Errorf("get Agent Sandbox: %w", err)
	}
	if resource.Spec.OperatingMode == "Suspended" {
		clearPublishedWorkspaceSource(a, handle.Properties["sandbox"])
		return sandbox.Status{Phase: sandbox.PhasePending, Ready: false, ReasonCode: "suspended"}, nil
	}
	_ = a.reconcileWorkspaceSource(ctx, handle, resource)
	isReady := ready(resource.Status.Conditions)
	endpoint, webEndpoint, endpointErr := a.podEndpoints(resource.Status.PodIPs)
	if isReady && endpointErr != nil {
		return sandbox.Status{}, fmt.Errorf("resolve ready Agent Sandbox Pod endpoint: %w", endpointErr)
	}
	access := a.readAccessEndpoints(ctx, handle, resource.Status.PodIPs)
	return sandbox.Status{Phase: kuberest.Phase(resource.Status.Conditions), Ready: isReady, Endpoint: endpoint, RunnerAccess: kuberest.DirectRunnerAccess(endpoint, webEndpoint), PodIP: firstRoutableIP(resource.Status.PodIPs), NodeName: resource.Status.NodeName, Access: access}, nil
}

func (a *Adapter) readAccessEndpoints(ctx context.Context, handle sandbox.Handle, podIPs []string) map[string]sandbox.AccessEndpoint {
	access := make(map[string]sandbox.AccessEndpoint)
	if len(podIPs) == 0 {
		return access
	}
	podIP := firstRoutableIP(podIPs)
	var service serviceRead
	if handle.Properties["accessService"] == "true" || strings.HasPrefix(handle.PublicTaskID, "development:") {
		_ = a.get(ctx, a.coreResourcePath("services", handle.Properties["sandbox"]), &service)
	}
	for _, port := range service.Spec.Ports {
		host, value, scope := podIP, port.Port, "cluster"
		if port.NodePort > 0 && a.advertisedNodeHost != "" {
			host, value, scope = a.advertisedNodeHost, port.NodePort, "node"
		}
		access[port.Name] = sandbox.AccessEndpoint{Host: host, Port: value, Scope: scope}
	}
	return access
}

// List discovers Agent Sandbox CRs independently of process-local route state.
func (a *Adapter) List(ctx context.Context) ([]sandbox.Handle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var result sandboxList
	resourcePath := a.sandboxResourcePath() + "?labelSelector=" + url.QueryEscape(managedByLabel+"=fusion,"+installationIDLabel+"="+a.installationID)
	if err := a.get(ctx, resourcePath, &result); err != nil {
		return nil, fmt.Errorf("list Agent Sandboxes: %w", err)
	}
	handles := make([]sandbox.Handle, 0, len(result.Items))
	for _, item := range result.Items {
		if !validDNSLabel(item.Metadata.Name) || item.Metadata.Labels[installationIDLabel] != a.installationID || item.Metadata.Labels[taskIDLabel] == "" {
			continue
		}
		workspaceID := item.Metadata.Annotations[workspaceIDKey]
		if workspaceID == "" {
			workspaceID = item.Metadata.Labels[workspaceIDKey]
		}
		handle := withSpecDigest(a.handle(item.Metadata.Name, item.Metadata.Labels[taskIDLabel], item.Metadata.Annotations[publicTaskIDKey], workspaceID), item.Metadata.Annotations[kubeworkload.SpecDigestKey])
		endpoint, webEndpoint, _ := a.podEndpoints(item.Status.PodIPs)
		handles = append(handles, withAgentRun(withEndpoint(handle, endpoint, webEndpoint), item.Metadata.Labels))
	}
	return handles, nil
}

func (a *Adapter) podEndpoints(podIPs []string) (string, string, error) {
	if value := firstRoutableIP(podIPs); value != "" {
		return "http://" + net.JoinHostPort(value, fmt.Sprintf("%d", a.runnerPort)), "http://" + net.JoinHostPort(value, fmt.Sprintf("%d", a.runnerWebPort)), nil
	}
	return "", "", errors.New("agent Sandbox status has no routable Pod IP")
}
