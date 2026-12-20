package agentsandbox

import (
	"encoding/json"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

type sourceScenario struct {
	name   string
	mutate func(*Adapter, *workspaceSourceAPI)
}

func TestWorkspaceSourceRejectsUnsafeVolumes(t *testing.T) {
	scenarios := []sourceScenario{
		{"untrusted-driver", func(a *Adapter, _ *workspaceSourceAPI) { a.workspaceSourceCSIDrivers = nil }},
		{"restore", func(a *Adapter, api *workspaceSourceAPI) {
			sourceClaimSpec(a, api)["dataSourceRef"] = map[string]any{"name": "restore"}
		}},
		{"static-volume", func(_ *Adapter, api *workspaceSourceAPI) { delete(sourcePVSpec(api), "csi") }},
		{"wrong-claim-uid", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["claimRef"].(map[string]any)["uid"] = "old-pvc"
		}},
		{"wrong-driver", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["csi"].(map[string]any)["driver"] = "foreign.csi"
		}},
		{"retain-volume", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["persistentVolumeReclaimPolicy"] = "Retain"
		}},
		{"old-volume", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/api/v1/persistentvolumes/pv-a"]["metadata"].(map[string]any)["creationTimestamp"] = "2020-01-01T00:00:00Z"
		}},
		{"unknown-class", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/apis/storage.k8s.io/v1/storageclasses/class-a"]["metadata"].(map[string]any)["uid"] = ""
		}},
		{"pending-volume", func(a *Adapter, api *workspaceSourceAPI) { delete(sourceClaimSpec(a, api), "volumeName") }},
	}
	runSourceScenarios(t, scenarios)
}

func TestWorkspaceSourceRejectsUnsafePods(t *testing.T) {
	scenarios := []sourceScenario{
		{"runner-started", func(a *Adapter, api *workspaceSourceAPI) {
			sourcePodObject(a, api)["status"].(map[string]any)["containerStatuses"] = []any{map[string]any{"name": "runner", "state": map[string]any{"running": map[string]any{}}}}
		}},
		{"init-restarted", func(a *Adapter, api *workspaceSourceAPI) {
			sourcePodObject(a, api)["status"].(map[string]any)["initContainerStatuses"].([]any)[0].(map[string]any)["restartCount"] = 1
		}},
		{"shared-pid", func(a *Adapter, api *workspaceSourceAPI) { sourcePodSpec(a, api)["shareProcessNamespace"] = true }},
		{"host-pid", func(a *Adapter, api *workspaceSourceAPI) { sourcePodSpec(a, api)["hostPID"] = true }},
		{"deleting-pod", func(a *Adapter, api *workspaceSourceAPI) {
			sourcePodObject(a, api)["metadata"].(map[string]any)["deletionTimestamp"] = "2026-10-15T00:00:03Z"
		}},
		{"extra-writer", func(a *Adapter, api *workspaceSourceAPI) {
			spec := sourcePodSpec(a, api)
			spec["containers"] = append(spec["containers"].([]any), map[string]any{"name": "writer"})
		}},
		{"wrong-owner", func(a *Adapter, api *workspaceSourceAPI) {
			sourcePodObject(a, api)["metadata"].(map[string]any)["ownerReferences"].([]any)[0].(map[string]any)["uid"] = "foreign"
		}},
		{"two-pods", func(a *Adapter, api *workspaceSourceAPI) {
			copy := sourceCloneMap(t, sourcePodObject(a, api))
			copy["metadata"].(map[string]any)["uid"] = "second"
			api.objects[a.coreResourcePath("pods", "pod-b")] = copy
		}},
	}
	runSourceScenarios(t, scenarios)
}

func runSourceScenarios(t *testing.T, scenarios []sourceScenario) {
	t.Helper()
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			a, api, handle, record := newBoundWorkspaceSource(t)
			api.mu.Lock()
			scenario.mutate(a, api)
			api.mu.Unlock()
			_ = a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle))
			api.mu.Lock()
			defer api.mu.Unlock()
			object := api.objects[a.coreResourcePath("configmaps", source.ConfigMapPrefix+record.Binding.Nonce[:40])]
			if object == nil {
				return
			}
			var result source.Result
			if err := json.Unmarshal([]byte(object["data"].(map[string]any)[source.ProviderDataKey].(string)), &result); err != nil {
				t.Fatal(err)
			}
			if result.Status != "unavailable" {
				t.Fatalf("unsafe source granted: %+v", result)
			}
		})
	}
}

func sourceClaimSpec(a *Adapter, api *workspaceSourceAPI) map[string]any {
	return api.objects[a.coreResourcePath("persistentvolumeclaims", "claim-a")]["spec"].(map[string]any)
}
func sourcePVSpec(api *workspaceSourceAPI) map[string]any {
	return api.objects["/api/v1/persistentvolumes/pv-a"]["spec"].(map[string]any)
}
func sourcePodObject(a *Adapter, api *workspaceSourceAPI) map[string]any {
	return api.objects[a.coreResourcePath("pods", "pod-a")]
}
func sourcePodSpec(a *Adapter, api *workspaceSourceAPI) map[string]any {
	return sourcePodObject(a, api)["spec"].(map[string]any)
}

func TestWorkspaceSourceRejectsChangedCommandsAndMounts(t *testing.T) {
	scenarios := []sourceScenario{
		{"runner-wrapper", func(a *Adapter, api *workspaceSourceAPI) {
			sourceRunner(a, api)["command"] = []any{"sh", "-c", "runner"}
		}},
		{"runner-args", func(a *Adapter, api *workspaceSourceAPI) { sourceRunner(a, api)["args"] = []any{"untrusted"} }},
		{"runner-lifecycle", func(a *Adapter, api *workspaceSourceAPI) { sourceRunner(a, api)["lifecycle"] = map[string]any{} }},
		{"init-extra-env", func(a *Adapter, api *workspaceSourceAPI) {
			init := sourcePodSpec(a, api)["initContainers"].([]any)[0].(map[string]any)
			init["env"] = append(init["env"].([]any), map[string]any{"name": "LD_PRELOAD", "value": "forged"})
		}},
		{"home-command", func(a *Adapter, api *workspaceSourceAPI) {
			sourcePodSpec(a, api)["initContainers"].([]any)[1].(map[string]any)["command"] = []any{"sh", "-c", "untrusted"}
		}},
		{"missing-mount", func(a *Adapter, api *workspaceSourceAPI) { sourceRunner(a, api)["volumeMounts"] = []any{} }},
		{"rw-marker", func(a *Adapter, api *workspaceSourceAPI) {
			for _, value := range sourceRunner(a, api)["volumeMounts"].([]any) {
				mount := value.(map[string]any)
				if mount["name"] == source.MarkerVolumeName {
					mount["readOnly"] = false
				}
			}
		}},
		{"foreign-pvc", func(a *Adapter, api *workspaceSourceAPI) {
			sourcePodSpec(a, api)["volumes"].([]any)[1].(map[string]any)["persistentVolumeClaim"].(map[string]any)["claimName"] = "other-claim"
		}},
		{"hostpath", func(a *Adapter, api *workspaceSourceAPI) {
			volumes := sourcePodSpec(a, api)["volumes"].([]any)
			volumes[0] = map[string]any{"name": "runtime", "hostPath": map[string]any{"path": "/"}}
		}},
		{"foreign-projection", func(a *Adapter, api *workspaceSourceAPI) {
			for _, value := range sourcePodSpec(a, api)["volumes"].([]any) {
				volume := value.(map[string]any)
				if volume["name"] == source.ProviderVolumeName {
					volume["configMap"].(map[string]any)["name"] = "other"
				}
			}
		}},
	}
	runSourceScenarios(t, scenarios)
}

func sourceRunner(a *Adapter, api *workspaceSourceAPI) map[string]any {
	return sourcePodSpec(a, api)["containers"].([]any)[0].(map[string]any)
}
