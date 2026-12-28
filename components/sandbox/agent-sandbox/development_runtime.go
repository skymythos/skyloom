package agentsandbox

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	workspacesourcev1 "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
)

type secretRead struct {
	Metadata objectMetadata    `json:"metadata"`
	Data     map[string]string `json:"data"`
}

// InspectDevelopmentRuntime 返回已停止个人环境的镜像及 runner seccomp 快照。
// 无效安全投影直接拒绝；后续升级以该快照及资源身份执行 CAS。
func (a *Adapter) InspectDevelopmentRuntime(ctx context.Context, handle sandbox.Handle) (sandbox.DevelopmentRuntimeImages, error) {
	if err := a.validateHandle(handle); err != nil {
		return sandbox.DevelopmentRuntimeImages{}, err
	}
	var resource sandboxRead
	if err := a.get(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), &resource); err != nil {
		return sandbox.DevelopmentRuntimeImages{}, err
	}
	if !a.isPersonalDevelopmentSandbox(resource, handle) || resource.Metadata.Annotations[kubeworkload.SpecDigestKey] != string(handle.SpecDigest) || !strings.EqualFold(resource.Spec.OperatingMode, "Suspended") {
		return sandbox.DevelopmentRuntimeImages{}, errors.New("development environment inspection fence mismatch")
	}
	return inspectRuntimeProjection(resource)
}

func inspectRuntimeProjection(resource sandboxRead) (sandbox.DevelopmentRuntimeImages, error) {
	result := sandbox.DevelopmentRuntimeImages{ResourceUID: resource.Metadata.UID, ResourceVersion: resource.Metadata.ResourceVersion}
	for _, c := range resource.Spec.PodTemplate.Spec.Containers {
		if c["name"] == "runner" {
			result.RunnerImage, _ = c["image"].(string)
			result.RuntimeIsolationRevision = observedRuntimeIsolation(c)

		}
	}
	for _, c := range resource.Spec.PodTemplate.Spec.InitContainers {
		if c["name"] == "development-home-init" {
			result.HomeInitImage, _ = c["image"].(string)
		}
		if c["name"] == workspacesourcev1.InitContainerName && c["image"] != result.RunnerImage {
			return result, errors.New("development environment source initializer image mismatch")
		}
	}
	spec := resource.Spec.PodTemplate.Spec
	if !runtimeImagesPinned(result) || !runtimeSeccompMatchesForInspection(spec.Containers, spec.InitContainers) {
		return result, errors.New("development environment runtime projection is incomplete")
	}
	return result, nil
}

// UpgradeDevelopmentRuntime 在单次 PodTemplate CAS 中切换镜像及部署配置指定的 seccomp。
// 只接受完整 source 或有 fence 的完整 target；传输失败后读回，混合投影始终拒绝。
func (a *Adapter) UpgradeDevelopmentRuntime(ctx context.Context, handle sandbox.Handle, from sandbox.DevelopmentRuntimeImages, toImage string) error {
	if err := a.validateHandle(handle); err != nil {
		return err
	}
	if !validRuntimeUpgrade(handle, from, toImage) {
		return errors.New("invalid Development Environment runtime upgrade")
	}
	path := a.sandboxResourcePath(handle.Properties["sandbox"])
	var resource sandboxRead
	if err := a.get(ctx, path, &resource); err != nil {
		return err
	}
	if err := checkResourceLifecycleVersion(ctx, resource.Metadata); err != nil {
		return err
	}
	if !a.runtimeUpgradeIdentityMatches(resource, handle, from.ResourceUID) {
		return errors.New("development environment upgrade fence mismatch")
	}
	if err := a.requireDevelopmentPodAbsent(ctx, handle); err != nil {
		return err
	}
	if err := a.ensureDevelopmentDaemonSecret(ctx, handle); err != nil {
		return err
	}
	state, containers, initContainers := a.developmentRuntimeState(resource, from, toImage)
	if state == "target" {
		if resource.Metadata.Annotations[runtimeImageFenceKey] == a.developmentRuntimeFence(toImage) && checkpointAnnotationsCleared(resource.Metadata.Annotations) {
			return nil
		}
		return errors.New("development environment target image is missing its runtime fence")
	}
	if state != "source" {
		return errors.New("development environment runtime images do not match upgrade journal")
	}
	// Controller 写入停止状态也会推进 resourceVersion，journal 中的版本不能阻止恢复。
	// 身份、停止状态、Pod 退出和源镜像已重新校验；用本次读取版本执行 CAS，
	// 例如 journal=17、当前=18 时允许提交，读取后再次变化仍由 Kubernetes 拒绝。
	clearPublishedWorkspaceSource(a, handle.Properties["sandbox"])
	patch := map[string]any{"metadata": map[string]any{"resourceVersion": resource.Metadata.ResourceVersion, "annotations": map[string]any{runtimeImageFenceKey: a.developmentRuntimeFence(toImage), checkpointFenceKey: nil, checkpointMetadataKey: nil}}, "spec": map[string]any{"podTemplate": map[string]any{"spec": map[string]any{"containers": containers, "initContainers": initContainers}}}}
	patchErr := a.patch(ctx, path, patch)
	return a.readbackRuntimeProjection(ctx, path, handle, resource.Metadata.UID, from, toImage, patchErr)
}

func (a *Adapter) requireDevelopmentPodAbsent(ctx context.Context, handle sandbox.Handle) error {
	selector := managedByLabel + "=fusion," + installationIDLabel + "=" + a.installationID + "," + taskIDLabel + "=" + handle.TaskID
	var pods podList
	if err := a.get(ctx, a.coreResourcePath("pods")+"?labelSelector="+url.QueryEscape(selector), &pods); err != nil {
		return err
	}
	if len(pods.Items) != 0 {
		return errors.New("development environment runtime Pod is still present")
	}
	return nil
}

func (a *Adapter) readbackRuntimeProjection(ctx context.Context, path string, handle sandbox.Handle, uid string, from sandbox.DevelopmentRuntimeImages, toImage string, patchErr error) error {
	// Both a successful response and a transport failure are read back. This
	// verifies that the controller object still has the same identity and base
	// fence before the journal is committed.
	var observed sandboxRead
	readbackCtx, cancelReadback := context.WithTimeout(context.WithoutCancel(ctx), runtimeUpgradeReadbackTimeout)
	defer cancelReadback()
	if err := a.get(readbackCtx, path, &observed); err != nil {
		return errors.Join(patchErr, errors.New("development environment runtime upgrade result is ambiguous"))
	}
	if err := checkResourceLifecycleVersion(readbackCtx, observed.Metadata); err != nil {
		return errors.Join(patchErr, err)
	}
	state, _, _ := a.developmentRuntimeState(observed, from, toImage)
	if a.runtimeUpgradeIdentityMatches(observed, handle, uid) && state == "target" && observed.Metadata.Annotations[runtimeImageFenceKey] == a.developmentRuntimeFence(toImage) && checkpointAnnotationsCleared(observed.Metadata.Annotations) {
		return nil
	}
	return errors.Join(patchErr, errors.New("development environment runtime upgrade did not apply"))
}

func runtimeImageState(resource sandboxRead, from sandbox.DevelopmentRuntimeImages, toImage string) (string, []map[string]any, []map[string]any) {
	containers, inits := resource.Spec.PodTemplate.Spec.Containers, resource.Spec.PodTemplate.Spec.InitContainers
	actual, err := inspectRuntimeProjection(resource)
	if err != nil {
		return "mixed", containers, inits
	}
	state := "mixed"
	if actual.RunnerImage == from.RunnerImage && actual.HomeInitImage == from.HomeInitImage && actual.RuntimeIsolationRevision == from.RuntimeIsolationRevision {
		state = "source"
	}
	if actual.RunnerImage == toImage && actual.HomeInitImage == toImage && actual.RuntimeIsolationRevision == "RuntimeDefault" && runtimeSeccompMatches(containers, inits) {
		state = "target"
	}
	projectRuntimeUpgrade(containers, inits, toImage)
	return state, containers, inits
}

func projectRuntimeUpgrade(containers, inits []map[string]any, image string) {
	for _, c := range containers {
		if c["name"] == "runner" {
			c["image"] = image
			setRuntimeDefault(c)
		}
	}
	for _, c := range inits {
		if c["name"] == "development-home-init" || c["name"] == workspacesourcev1.InitContainerName {
			c["image"] = image
		}
	}
}

func imageFence(image string) string {
	sum := sha256.Sum256([]byte(image))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func runtimeImagesPinned(images sandbox.DevelopmentRuntimeImages) bool {
	return sandbox.DigestPinnedImage(images.RunnerImage) && sandbox.DigestPinnedImage(images.HomeInitImage)
}

func validRuntimeUpgrade(handle sandbox.Handle, from sandbox.DevelopmentRuntimeImages, image string) bool {
	return strings.HasPrefix(handle.TaskID, "dev-") && runtimeImagesPinned(from) && sandbox.DigestPinnedImage(image)
}

func (a *Adapter) runtimeUpgradeIdentityMatches(resource sandboxRead, handle sandbox.Handle, uid string) bool {
	return a.isPersonalDevelopmentSandbox(resource, handle) && resource.Metadata.UID == uid && resource.Metadata.Annotations[kubeworkload.SpecDigestKey] == string(handle.SpecDigest) && strings.EqualFold(resource.Spec.OperatingMode, "Suspended")
}

func (a *Adapter) ensureDevelopmentDaemonSecret(ctx context.Context, handle sandbox.Handle) error {
	if len(a.developmentDaemonTokenKey) < 32 {
		return nil
	}
	secretName := handle.Properties["secret"]
	if secretName == "" {
		secretName = handle.Properties["sandbox"]
	}
	secretPath := a.coreResourcePath("secrets", secretName)
	var secret secretRead
	if err := a.get(ctx, secretPath, &secret); err != nil {
		return err
	}
	if err := checkResourceLifecycleVersion(ctx, secret.Metadata); err != nil {
		return err
	}
	if secret.Metadata.Name != secretName || !a.ownsLifecycleResource(secret.Metadata, handle.TaskID, string(handle.SpecDigest), "") {
		return errors.New("development environment secret ownership mismatch")
	}
	if strings.TrimSpace(secret.Data[sandboxtoken.DaemonTokenEnv]) != "" {
		return nil
	}
	tok := sandboxtoken.DeriveDaemonToken(a.developmentDaemonTokenKey, "development", handle.TaskID, 1)
	encoded := base64.StdEncoding.EncodeToString([]byte(tok))
	patch := map[string]any{
		"metadata": map[string]any{"resourceVersion": secret.Metadata.ResourceVersion},
		"data":     map[string]any{sandboxtoken.DaemonTokenEnv: encoded},
	}
	return a.patch(ctx, secretPath, patch)
}
