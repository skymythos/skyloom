package agentsandbox

import (
	"encoding/json"
	"errors"
	"reflect"
)

// workflowContainerMounts 要求每个挂载有明确职责，防止相同emptyDir以第二路径绕过内容根保护。
func workflowContainerMounts(container map[string]any, expected map[string][3]any, optionalCapabilities bool) error {
	raw, err := json.Marshal(container["volumeMounts"])
	if err != nil {
		return err
	}
	var mounts []map[string]any
	if err = json.Unmarshal(raw, &mounts); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, mount := range mounts {
		name, _ := mount["name"].(string)
		if seen[name] {
			return errors.New("workflow source duplicate mount")
		}
		seen[name] = true
		wanted, ok := expected[name]
		if optionalCapabilityMount(ok, optionalCapabilities, name) {
			wanted, ok = [3]any{"/var/lib/fusion/capabilities", "", true}, true
		}
		if !ok || !sourceMountMatches(mount, wanted) {
			return errors.New("workflow source unexpected mount")
		}
		delete(expected, name)
	}
	if len(expected) != 0 {
		return errors.New("workflow source mount missing")
	}
	return nil
}

func optionalCapabilityMount(known, optional bool, name string) bool {
	return !known && optional && name == "capabilities"
}

// workflowContainersMatch 只忽略Kubernetes不影响进程身份的默认字段；未知额外字段拒绝。
func workflowContainersMatch(actual, wanted []map[string]any) bool {
	if len(actual) != len(wanted) {
		return false
	}
	for i := range actual {
		observed, ok := sourceIdentityFields(actual[i])
		if !ok {
			return false
		}
		expected, ok := sourceIdentityFields(wanted[i])
		if !ok || !reflect.DeepEqual(normalizeSourceContainer(observed), normalizeSourceContainer(expected)) {
			return false
		}
	}
	return true
}

func sourceIdentityFields(container map[string]any) (map[string]any, bool) {
	result := map[string]any{}
	for key, value := range container {
		switch key {
		case "imagePullPolicy", "terminationMessagePath", "terminationMessagePolicy", "resources", "ports":
			// 这些字段不改变进程、挂载、环境或权限；Kubernetes会补齐探针默认值。
		case "name", "image", "command", "args", "env", "envFrom", "volumeMounts", "volumeDevices", "securityContext", "lifecycle", "restartPolicy", "workingDir", "stdin", "stdinOnce", "tty":
			result[key] = value
		case "readinessProbe", "livenessProbe", "startupProbe":
			probe, valid := workflowSourceProbe(container, value)
			if !valid {
				return nil, false
			}
			result[key] = probe
		default:
			return nil, false
		}
	}
	return result, true
}

func normalizeSourceContainer(container map[string]any) map[string]any {
	// API省略EnvVar的空value，与模板显式空字符串语义相同。
	raw, _ := json.Marshal(container)
	var copy map[string]any
	_ = json.Unmarshal(raw, &copy)
	environment, _ := copy["env"].([]any)
	for _, value := range environment {
		entry, _ := value.(map[string]any)
		if entry["value"] == "" {
			delete(entry, "value")
		}
		from, _ := entry["valueFrom"].(map[string]any)
		field, _ := from["fieldRef"].(map[string]any)
		if field["apiVersion"] == "v1" {
			delete(field, "apiVersion")
		}
	}
	return copy
}
