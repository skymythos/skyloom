package agentsandbox

import (
	"encoding/json"
	"fmt"
	"slices"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func sourcePodMounts(pod sourcePod, binding source.Binding) error {
	homeVolume := "workspace"
	for _, volume := range pod.Spec.Volumes {
		if err := sourceVolumeAllowed(volume, binding); err != nil {
			return err
		}
		if volume["name"] == "home" {
			homeVolume = "home"
		}
	}
	runner := map[string][][3]any{"workspace": {{"/workspace", "workspace", false}}, source.ProviderVolumeName: {{source.ProviderMount, "", true}}, source.MarkerVolumeName: {{source.MarkerMount, "", true}}}
	runner[homeVolume] = append(runner[homeVolume], [3]any{"/home/fusion", "fusion", false})
	home := map[string][][3]any{"workspace": {{"/workspace-volume", "", false}}}
	home[homeVolume] = append(home[homeVolume], [3]any{"/home-volume", "", false})
	groups := []struct {
		container map[string]any
		expected  map[string][][3]any
	}{
		{pod.Spec.Containers[0], runner},
		{pod.Spec.InitContainers[0], map[string][][3]any{"workspace": {{source.InitVolumeRoot, "", false}}, source.ProviderVolumeName: {{source.ProviderMount, "", true}}, source.MarkerVolumeName: {{source.MarkerMount, "", false}}}},
		{pod.Spec.InitContainers[1], home},
	}
	for _, group := range groups {
		if err := sourceContainerMounts(group.container, group.expected); err != nil {
			return err
		}
	}
	return nil
}

func sourceVolumeAllowed(volume map[string]any, binding source.Binding) error {
	name, _ := volume["name"].(string)
	switch name {
	case "workspace", "home":
		claim, _ := volume["persistentVolumeClaim"].(map[string]any)
		if claim["claimName"] != binding.PVCName || len(volume) != 2 {
			return fmt.Errorf("source PVC mount mismatch")
		}
	case source.ProviderVolumeName:
		config, _ := volume["configMap"].(map[string]any)
		if !sourceProjectionMatches(config, binding.Nonce) || len(volume) != 2 {
			return fmt.Errorf("source projection mismatch")
		}
	default:
		if volume["emptyDir"] == nil || len(volume) != 2 {
			return fmt.Errorf("source foreign volume unsupported")
		}
	}
	return nil
}

func sourceContainerMounts(container map[string]any, expected map[string][][3]any) error {
	encoded, err := json.Marshal(container["volumeMounts"])
	if err != nil {
		return err
	}
	var mounts []map[string]any
	if err := json.Unmarshal(encoded, &mounts); err != nil {
		return err
	}
	for _, mount := range mounts {
		name, _ := mount["name"].(string)
		wanted, protected := expected[name]
		if !protected {
			if slices.Contains([]string{"workspace", "home", source.MarkerVolumeName, source.ProviderVolumeName}, name) {
				return fmt.Errorf("source unexpected protected mount")
			}
			continue
		}
		index := slices.IndexFunc(wanted, func(value [3]any) bool { return sourceMountMatches(mount, value) })
		if index < 0 {
			return fmt.Errorf("source protected mount mismatch")
		}
		remaining := slices.Delete(wanted, index, index+1)
		if len(remaining) == 0 {
			delete(expected, name)
		} else {
			expected[name] = remaining
		}
	}
	if len(expected) != 0 {
		return fmt.Errorf("source required mount missing")
	}
	return nil
}

func sourceMountMatches(mount map[string]any, wanted [3]any) bool {
	subPath, _ := mount["subPath"].(string)
	readOnly, _ := mount["readOnly"].(bool)
	return mount["mountPath"] == wanted[0] && subPath == wanted[1] && readOnly == wanted[2] && mount["subPathExpr"] == nil && mount["mountPropagation"] == nil
}

func sourceProjectionMatches(config map[string]any, nonce string) bool {
	return config["name"] == source.ConfigMapPrefix+nonce[:40] && config["items"] == nil && config["optional"] == true
}
