package kubeworkload

import (
	"fmt"
	"slices"
	"strings"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func validateSourceEnvironment(spec sandbox.SandboxSpec) error {
	if slices.ContainsFunc(spec.Bootstrap.Runtime.Env, func(env sandbox.EnvVar) bool { return reservedSourceEnvironment(env.Name) }) {
		return fmt.Errorf("reserved workspace source environment")
	}
	for _, lease := range specLeaseReferences(spec) {
		if slices.ContainsFunc(lease.Bindings, reservedSourceEnvironment) {
			return fmt.Errorf("reserved workspace source secret binding")
		}
	}
	return nil
}

func reservedSourceEnvironment(name string) bool {
	return strings.HasPrefix(name, "FUSION_WORKSPACE_SOURCE_")
}

// addWorkspaceSource only accepts a binding re-read and reserved by the provider.
func addWorkspaceSource(spec map[string]any, runner map[string]any, task Task, image string) {
	if task.WorkspaceSource == nil || task.WorkspaceSourceDisabled {
		return
	}
	binding := task.WorkspaceSource
	environment := []any{
		map[string]any{"name": source.PodUIDEnv, "valueFrom": map[string]any{"fieldRef": map[string]string{"fieldPath": "metadata.uid"}}},
		map[string]any{"name": source.NonceEnv, "value": binding.Nonce},
	}
	providerMount := map[string]any{"name": source.ProviderVolumeName, "mountPath": source.ProviderMount, "readOnly": true}
	markerMount := map[string]any{"name": source.MarkerVolumeName, "mountPath": source.MarkerMount, "readOnly": true}
	runner["env"] = append(sourceSlice(runner["env"]), environment...)
	runner["volumeMounts"] = append(sourceSlice(runner["volumeMounts"]), providerMount, markerMount)
	init := map[string]any{
		"name": source.InitContainerName, "image": image,
		"command": []string{"/app/fusion-harness", "sandbox", "workspace-source-init"},
		"env":     environment, "securityContext": containerSecurityObject(),
		"volumeMounts": []any{providerMount, map[string]any{"name": source.MarkerVolumeName, "mountPath": source.MarkerMount}, map[string]any{"name": "workspace", "mountPath": source.InitVolumeRoot}},
	}
	spec["initContainers"] = append([]any{init}, sourceSlice(spec["initContainers"])...)
	spec["volumes"] = append(sourceSlice(spec["volumes"]),
		map[string]any{"name": source.ProviderVolumeName, "configMap": map[string]any{"name": source.ConfigMapPrefix + binding.Nonce[:40], "optional": true}},
		map[string]any{"name": source.MarkerVolumeName, "emptyDir": map[string]any{}},
	)
}

func sourceSlice(value any) []any {
	if value == nil {
		return nil
	}
	return value.([]any)
}

// WorkflowSourceCloneCommand 返回来源验证允许的固定初始化命令，避免验证器复制Shell实现后漂移。
// 返回副本，调用方不能修改后续模板使用的命令。
func WorkflowSourceCloneCommand() []string {
	command := repositoryCloneContainer("", Task{}, "")["command"].([]string)
	return append([]string(nil), command...)
}
