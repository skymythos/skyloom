package agentsandbox

import (
	"encoding/json"
	"testing"
)

func TestWorkspaceSourceSharedPVCMountsPreserveFences(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		for _, mutation := range []string{"none", "duplicate", "wrong path", "wrong PVC"} {
			t.Run(mutation+map[bool]string{false: "/shared", true: "/legacy"}[legacy], func(t *testing.T) {
				adapter, api, _, record := newBoundWorkspaceSource(t)
				api.mu.Lock()
				data, err := json.Marshal(sourcePodObject(adapter, api))
				api.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				var pod sourcePod
				if err := json.Unmarshal(data, &pod); err != nil {
					t.Fatal(err)
				}
				if legacy {
					pod.Spec.Volumes = append(pod.Spec.Volumes, map[string]any{"name": "home", "persistentVolumeClaim": map[string]any{"claimName": record.Binding.PVCName}})
				}
				for _, container := range []map[string]any{pod.Spec.Containers[0], pod.Spec.InitContainers[1]} {
					mounts := container["volumeMounts"].([]any)
					for _, value := range mounts {
						mount := value.(map[string]any)
						if mount["mountPath"] != "/home/fusion" && mount["mountPath"] != "/home-volume" {
							continue
						}
						if legacy {
							mount["name"] = "home"
						}
						if mutation == "wrong path" {
							mount["mountPath"] = "/foreign"
						}
						if mutation == "duplicate" {
							container["volumeMounts"] = append(mounts, value)
						}
					}
				}
				if mutation == "wrong PVC" {
					for _, volume := range pod.Spec.Volumes {
						if claim, ok := volume["persistentVolumeClaim"].(map[string]any); ok {
							claim["claimName"] = "foreign-claim"
						}
					}
				}
				if err := sourcePodMounts(pod, record.Binding); (err == nil) != (mutation == "none") {
					t.Fatalf("mount validation: %v", err)
				}
			})
		}
	}
}
