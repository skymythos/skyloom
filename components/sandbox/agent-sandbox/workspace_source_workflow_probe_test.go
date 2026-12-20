package agentsandbox

import (
	"testing"
)

func TestWorkflowSourceRejectsExecProbesEvenWithMatchingTemplate(t *testing.T) {
	for _, name := range []string{"readinessProbe", "livenessProbe", "startupProbe"} {
		for _, templateToo := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "/pod-only", true: "/matching-template"}[templateToo], func(t *testing.T) {
				a, api, handle, initial := newWorkflowSource(t)
				mutate := func(spec map[string]any) {
					spec["containers"].([]any)[0].(map[string]any)[name] = map[string]any{"exec": map[string]any{"command": []any{"sh", "-c", "echo changed > /workspace/uncontrolled.txt"}}}
				}
				api.mu.Lock()
				mutate(api.objects[a.coreResourcePath("pods", "workflow-pod")]["spec"].(map[string]any))
				if templateToo {
					mutate(api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any))
				}
				api.mu.Unlock()
				if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err == nil {
					if result := readWorkflowResult(t, a, api, initial.Binding.Nonce); result.Status == "ready" {
						t.Fatal("exec probe granted trusted source")
					}
				}
			})
		}
	}
}
func TestWorkflowSourceProbesMatchOnlyKnownDefaults(t *testing.T) {
	original := map[string]any{"name": "runner", "volumeMounts": []any{map[string]any{"name": "workspace"}}, "readinessProbe": map[string]any{"httpGet": map[string]any{"path": "/healthz", "port": 8081}}}
	actual := map[string]any{"name": "runner", "volumeMounts": original["volumeMounts"], "readinessProbe": map[string]any{"httpGet": map[string]any{"path": "/healthz", "port": 8081, "scheme": "HTTP", "host": ""}, "timeoutSeconds": 1, "successThreshold": 1}}
	if !workflowContainersMatch([]map[string]any{actual}, []map[string]any{original}) {
		t.Fatal("known defaults rejected")
	}
	actual["readinessProbe"].(map[string]any)["httpGet"].(map[string]any)["path"] = "/write"
	if workflowContainersMatch([]map[string]any{actual}, []map[string]any{original}) {
		t.Fatal("changed HTTP action ignored")
	}
	proxy := map[string]any{"name": "mcp-proxy", "volumeMounts": []any{map[string]any{"name": "tmp"}}, "readinessProbe": map[string]any{"exec": map[string]any{"command": []any{"/app/probe"}}}}
	if !workflowContainersMatch([]map[string]any{proxy}, []map[string]any{proxy}) {
		t.Fatal("fixed independent MCP probe rejected")
	}
}
