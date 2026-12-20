package agentsandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

var errSourceObservationPending = errors.New("source Pod observation pending")

func sourceStringSliceEqual(value any, expected []string) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	var actual []string
	return json.Unmarshal(encoded, &actual) == nil && reflect.DeepEqual(actual, expected)
}

func sourceEnvironmentMatches(value any, nonce string) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	var env []map[string]any
	if json.Unmarshal(encoded, &env) != nil {
		return false
	}
	nonceCount, podCount := 0, 0
	for _, entry := range env {
		switch entry["name"] {
		case source.NonceEnv:
			if entry["value"] != nonce || entry["valueFrom"] != nil {
				return false
			}
			nonceCount++
		case source.PodUIDEnv:
			if !sourcePodUIDEntry(entry) {
				return false
			}
			podCount++
		}
	}
	return nonceCount == 1 && podCount == 1
}

func sourcePodSafe(pod sourcePod, binding source.Binding) error {
	if err := sourcePodIsolation(pod); err != nil {
		return err
	}
	if err := sourcePodCommands(pod, binding); err != nil {
		return err
	}
	if err := sourcePodMounts(pod, binding); err != nil {
		return err
	}
	if pod.Spec.NodeName == "" {
		return errSourceObservationPending
	}
	return sourcePodNotStarted(pod)
}

func sourcePodIsolation(pod sourcePod) error {
	spec := pod.Spec
	if pod.Metadata.UID == "" || pod.Metadata.DeletionTimestamp != nil {
		return fmt.Errorf("source Pod identity missing")
	}
	if spec.HostPID || spec.HostIPC || spec.HostNetwork || spec.ShareProcessNamespace {
		return fmt.Errorf("source Pod namespace unsupported")
	}
	return sourcePodTopology(pod)
}

func sourcePodTopology(pod sourcePod) error {
	spec := pod.Spec
	if spec.RestartPolicy != "Never" || spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
		return fmt.Errorf("source Pod lifecycle unsupported")
	}
	if len(spec.Containers) != 1 || len(spec.InitContainers) != 2 || len(spec.EphemeralContainers) != 0 {
		return fmt.Errorf("source Pod writer count unsupported")
	}
	return nil
}

func sourcePodCommands(pod sourcePod, binding source.Binding) error {
	runner, init, home := pod.Spec.Containers[0], pod.Spec.InitContainers[0], pod.Spec.InitContainers[1]
	if !sourceFixedContainer(runner, "runner", binding.RunnerImage, []string{"/app/fusion-harness", "sandbox"}) || !sourceEnvironmentMatches(runner["env"], binding.Nonce) {
		return fmt.Errorf("source Runner command mismatch")
	}
	if !sourceFixedContainer(init, source.InitContainerName, binding.RunnerImage, []string{"/app/fusion-harness", "sandbox", "workspace-source-init"}) || !sourceInitEnvironmentMatches(init["env"], binding.Nonce) {
		return fmt.Errorf("source init command mismatch")
	}
	command := "umask 077\nmkdir -p /home-volume/fusion /workspace-volume/workspace\nchmod 0700 /home-volume/fusion /workspace-volume/workspace"
	if !sourceFixedContainer(home, "development-home-init", binding.RunnerImage, []string{"sh", "-ec", command}) || home["env"] != nil || home["envFrom"] != nil {
		return fmt.Errorf("source home initializer mismatch")
	}
	return nil
}

func sourceFixedContainer(container map[string]any, name, image string, command []string) bool {
	if container["name"] != name || container["image"] != image || !sourceStringSliceEqual(container["command"], command) {
		return false
	}
	if args, ok := container["args"]; ok && !sourceStringSliceEqual(args, []string{}) {
		return false
	}
	if container["restartPolicy"] != nil || container["envFrom"] != nil || container["lifecycle"] != nil {
		return false
	}
	return sourceContainerSecurity(container)
}

func sourceContainerSecurity(container map[string]any) bool {
	security, _ := container["securityContext"].(map[string]any)
	capabilities, _ := security["capabilities"].(map[string]any)
	return security["allowPrivilegeEscalation"] == false && security["readOnlyRootFilesystem"] == true && security["runAsNonRoot"] == true && security["privileged"] != true && capabilities["add"] == nil && sourceStringSliceEqual(capabilities["drop"], []string{"ALL"})
}

func sourcePodNotStarted(pod sourcePod) error {
	for _, status := range pod.Status.ContainerStatuses {
		if status.RestartCount != 0 || len(status.State.Running) != 0 || len(status.State.Terminated) != 0 {
			return fmt.Errorf("source Runner already started")
		}
	}
	return sourceInitNotStarted(pod)
}

func sourceInitNotStarted(pod sourcePod) error {
	found := false
	for _, status := range pod.Status.InitContainerStatuses {
		if status.RestartCount != 0 || len(status.State.Terminated) != 0 {
			return fmt.Errorf("source init already completed or restarted")
		}
		if status.Name == source.InitContainerName {
			found = true
			continue
		}
		if len(status.State.Running) != 0 {
			return fmt.Errorf("source writer initializer started")
		}
	}
	if !found {
		return errSourceObservationPending
	}
	return nil
}

func sourcePodUIDEntry(entry map[string]any) bool {
	from, _ := entry["valueFrom"].(map[string]any)
	field, _ := from["fieldRef"].(map[string]any)
	return entry["value"] == nil && field["fieldPath"] == "metadata.uid"
}

func sourceInitEnvironmentMatches(value any, nonce string) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	var env []any
	return json.Unmarshal(encoded, &env) == nil && len(env) == 2 && sourceEnvironmentMatches(value, nonce)
}
