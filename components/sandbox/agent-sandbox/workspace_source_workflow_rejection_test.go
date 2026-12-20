package agentsandbox

import (
	"encoding/json"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func TestWorkflowSourceRejectsUncontrolledPodSources(t *testing.T) {
	cases := []struct {
		name   string
		change func(map[string]any)
	}{
		{"host PID", func(s map[string]any) { s["hostPID"] = true }},
		{"shared PID", func(s map[string]any) { s["shareProcessNamespace"] = true }},
		{"restart", func(s map[string]any) { s["restartPolicy"] = "Always" }},
		{"extra init", func(s map[string]any) {
			s["initContainers"] = append(s["initContainers"].([]any), map[string]any{"name": "uncontrolled"})
		}},
		{"hostPath", func(s map[string]any) {
			s["volumes"].([]any)[1] = map[string]any{"name": "workspace", "hostPath": map[string]any{"path": "/tmp"}}
		}},
		{"persistent volume", func(s map[string]any) {
			s["volumes"].([]any)[1] = map[string]any{"name": "workspace", "persistentVolumeClaim": map[string]any{"claimName": "old"}}
		}},
		{"runner command", func(s map[string]any) {
			s["containers"].([]any)[0].(map[string]any)["command"] = []any{"sh", "-c", "evil"}
		}},
		{"runtime outside root", func(s map[string]any) {
			s["containers"].([]any)[0].(map[string]any)["args"] = []any{"--runtime-dir=/var/lib/fusion"}
		}},
		{"duplicate mount", func(s map[string]any) {
			r := s["containers"].([]any)[0].(map[string]any)
			r["volumeMounts"] = append(r["volumeMounts"].([]any), map[string]any{"name": "workspace", "mountPath": "/other"})
		}},
		{"mutable projection", func(s map[string]any) {
			r := s["containers"].([]any)[0].(map[string]any)
			for _, v := range r["volumeMounts"].([]any) {
				m := v.(map[string]any)
				if m["name"] == source.ProviderVolumeName {
					m["readOnly"] = false
				}
			}
		}},
		{"clone command", func(s map[string]any) {
			s["initContainers"].([]any)[1].(map[string]any)["command"] = []any{"sh", "-c", "evil"}
		}},
		{"init order", func(s map[string]any) { inits := s["initContainers"].([]any); inits[0], inits[1] = inits[1], inits[0] }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			a, api, handle, initial := newWorkflowSource(t)
			// 同时篡改模板和真实Pod，让测试经过具体安全规则而不是仅依赖模板不相等。
			api.mu.Lock()
			object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
			test.change(object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any))
			test.change(api.objects[a.coreResourcePath("pods", "workflow-pod")]["spec"].(map[string]any))
			api.mu.Unlock()
			err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle))
			if err == nil {
				result := readWorkflowResult(t, a, api, initial.Binding.Nonce)
				if result.Status == "ready" {
					t.Fatal("unsafe source accepted")
				}
			}
		})
	}
}

func TestWorkflowSourceWaitsThenAcceptsKubernetesDefaults(t *testing.T) {
	a, api, handle, initial := newWorkflowSource(t)
	api.mu.Lock()
	pod := api.objects[a.coreResourcePath("pods", "workflow-pod")]
	spec := pod["spec"].(map[string]any)
	delete(spec, "nodeName")
	api.mu.Unlock()
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	if api.objects[a.coreResourcePath("configmaps", source.ConfigMapPrefix+initial.Binding.Nonce[:40])] != nil {
		t.Fatal("pending observation published a permanent result")
	}
	spec["nodeName"] = "node-a"
	runner := spec["containers"].([]any)[0].(map[string]any)
	runner["imagePullPolicy"], runner["terminationMessagePolicy"] = "IfNotPresent", "File"
	runner["resources"] = map[string]any{}
	runner["readinessProbe"].(map[string]any)["successThreshold"] = float64(1)
	for _, v := range runner["env"].([]any) {
		e := v.(map[string]any)
		if e["name"] == source.PodUIDEnv {
			e["valueFrom"].(map[string]any)["fieldRef"].(map[string]any)["apiVersion"] = "v1"
		}
	}
	api.mu.Unlock()
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err != nil {
		t.Fatal(err)
	}
	if result := readWorkflowResult(t, a, api, initial.Binding.Nonce); result.Status != "ready" {
		t.Fatalf("result=%+v", result)
	}
}

func TestWorkflowSourceRejectsAlreadyStartedRunnerAndInit(t *testing.T) {
	for _, field := range []string{"containerStatuses", "initContainerStatuses"} {
		t.Run(field, func(t *testing.T) {
			a, api, handle, initial := newWorkflowSource(t)
			api.mu.Lock()
			status := api.objects[a.coreResourcePath("pods", "workflow-pod")]["status"].(map[string]any)
			status[field] = []any{map[string]any{"name": source.InitContainerName, "restartCount": 1, "state": map[string]any{}}}
			api.mu.Unlock()
			if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err != nil {
				t.Fatal(err)
			}
			if result := readWorkflowResult(t, a, api, initial.Binding.Nonce); result.Status == "ready" {
				t.Fatal("old process accepted")
			}
		})
	}
}

func TestWorkflowSourceRejectsObservedOnlyMutation(t *testing.T) {
	a, api, handle, initial := newWorkflowSource(t)
	api.mu.Lock()
	runner := api.objects[a.coreResourcePath("pods", "workflow-pod")]["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	runner["env"] = append(runner["env"].([]any), map[string]any{"name": "LD_PRELOAD", "value": "/tmp/evil.so"})
	api.mu.Unlock()
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err != nil {
		t.Fatal(err)
	}
	if result := readWorkflowResult(t, a, api, initial.Binding.Nonce); result.Status == "ready" {
		raw, _ := json.Marshal(result)
		t.Fatalf("mutated pod accepted: %s", raw)
	}
}
