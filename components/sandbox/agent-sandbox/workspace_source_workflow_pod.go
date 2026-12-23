package agentsandbox

import (
	"errors"
	"maps"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

// workflowSourcePodSafe 验证真实Pod，不能只凭模板或emptyDir类型推断没有旧写者。
// 来源在首个init等待期间固定；后续clone只使用平台固定命令，Runner启动后不得再签来源。
func workflowSourcePodSafe(pod sourcePod, resource sandboxRead, binding source.Binding) error {
	s := pod.Spec
	if err := workflowSourceIsolation(pod); err != nil {
		return err
	}
	if !workflowContainersMatch(s.Containers, resource.Spec.PodTemplate.Spec.Containers) || !workflowContainersMatch(s.InitContainers, resource.Spec.PodTemplate.Spec.InitContainers) {
		return errors.New("workflow source Pod differs from reserved template")
	}
	if err := workflowSourceCommands(pod, binding); err != nil {
		return err
	}
	if err := workflowSourceMounts(pod, binding); err != nil {
		return err
	}
	if s.NodeName == "" {
		return errSourceObservationPending
	}
	return sourcePodNotStarted(pod)
}

func workflowSourceIsolation(pod sourcePod) error {
	s := pod.Spec
	if pod.Metadata.UID == "" || pod.Metadata.DeletionTimestamp != nil || s.HostPID || s.HostIPC || s.HostNetwork || s.ShareProcessNamespace {
		return errors.New("workflow source namespace unsupported")
	}
	return workflowSourceTopology(pod)
}
func workflowSourceTopology(pod sourcePod) error {
	s := pod.Spec
	if s.RestartPolicy != "Never" || s.AutomountServiceAccountToken == nil || *s.AutomountServiceAccountToken || len(s.EphemeralContainers) != 0 || len(s.Containers) < 1 || len(s.InitContainers) < 1 {
		return errors.New("workflow source lifecycle unsupported")
	}
	return nil
}

func workflowSourceCommands(pod sourcePod, binding source.Binding) error {
	if err := workflowSourceRunner(pod.Spec.Containers[0], binding); err != nil {
		return err
	}
	init := pod.Spec.InitContainers[0]
	if !sourceFixedContainer(init, source.InitContainerName, binding.RunnerImage, []string{"/app/fusion-harness", "sandbox", "workspace-source-init"}) || !sourceInitEnvironmentMatches(init["env"], binding.Nonce) {
		return errors.New("workflow source init mismatch")
	}
	for _, container := range pod.Spec.InitContainers[1:] {
		if !workflowSourceInitializer(container, binding.RunnerImage) {
			return errors.New("workflow source initializer unsupported")
		}
	}
	for _, container := range pod.Spec.Containers[1:] {
		name, _ := container["name"].(string)
		if !strings.HasPrefix(name, "mcp-") || !sourceContainerSecurity(container) || container["lifecycle"] != nil {
			return errors.New("workflow source sidecar unsupported")
		}
	}
	return nil
}

func workflowSourceRunner(runner map[string]any, binding source.Binding) error {
	copyRunner := make(map[string]any, len(runner))
	maps.Copy(copyRunner, runner)
	delete(copyRunner, "args")
	if !sourceFixedContainer(copyRunner, "runner", binding.RunnerImage, []string{"/app/fusion-harness", "workflow"}) || !sourceStringSliceEqual(runner["args"], []string{"--runtime-dir=" + source.WorkflowRuntimeRoot}) || !sourceEnvironmentMatches(runner["env"], binding.Nonce) {
		return errors.New("workflow source Runner mismatch")
	}
	return nil
}

func workflowSourceInitializer(container map[string]any, image string) bool {
	switch container["name"] {
	case "repository-clone":
		return sourceFixedContainer(container, "repository-clone", image, kubeworkload.WorkflowSourceCloneCommand())
	case "capability-materializer":
		value, _ := container["image"].(string)
		return value != "" && sourceFixedContainer(container, "capability-materializer", value, []string{"/app/fusion-capability-materializer"})
	default:
		return false
	}
}

func workflowSourceMounts(pod sourcePod, binding source.Binding) error {
	if err := workflowSourceVolumes(pod, binding); err != nil {
		return err
	}
	runner := map[string][3]any{"workspace": {"/workspace", "", false}, "runtime": {"/var/lib/fusion", "", false}, "home": {"/home/fusion", "", false}, "tmp": {"/tmp", "", false}, "agent-session": {"/var/run/fusion-agent", "", false}, "agent-owner": {"/var/run/fusion-owner", "", false}, source.ProviderVolumeName: {source.ProviderMount, "", true}, source.MarkerVolumeName: {source.MarkerMount, "", true}}
	if err := workflowContainerMounts(pod.Spec.Containers[0], runner, true); err != nil {
		return err
	}
	first := map[string][3]any{"workspace": {source.InitVolumeRoot, "", false}, source.ProviderVolumeName: {source.ProviderMount, "", true}, source.MarkerVolumeName: {source.MarkerMount, "", false}}
	if err := workflowContainerMounts(pod.Spec.InitContainers[0], first, false); err != nil {
		return err
	}
	return workflowSourceAuxiliaryMounts(pod)
}

func workflowSourceVolumes(pod sourcePod, binding source.Binding) error {
	for _, volume := range pod.Spec.Volumes {
		if volume["name"] == source.ProviderVolumeName {
			if err := sourceVolumeAllowed(volume, binding); err != nil {
				return err
			}
		} else if volume["emptyDir"] == nil || len(volume) != 2 {
			return errors.New("workflow source foreign volume")
		}
	}
	return nil
}

func workflowSourceAuxiliaryMounts(pod sourcePod) error {
	for _, container := range pod.Spec.InitContainers[1:] {
		expected := map[string][3]any{"tmp": {"/tmp", "", false}}
		if container["name"] == "repository-clone" {
			expected["workspace"] = [3]any{"/workspace", "", false}
		} else {
			expected["capabilities"] = [3]any{"/var/lib/fusion/capabilities", "", false}
		}
		if err := workflowContainerMounts(container, expected, false); err != nil {
			return err
		}
	}
	for _, container := range pod.Spec.Containers[1:] {
		if err := workflowContainerMounts(container, map[string][3]any{"tmp": {"/tmp", "", false}}, true); err != nil {
			return err
		}
	}
	return nil
}
