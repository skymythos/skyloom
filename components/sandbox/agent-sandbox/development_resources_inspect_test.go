package agentsandbox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestDevelopmentResourceInspectRejectsInvalidObservedState(t *testing.T) {
	for _, scenario := range []string{"foreign handle", "missing CR", "foreign owner", "stale lifecycle", "missing PVC", "volume without PVC", "different home claim", "broken runtime", "invalid resource JSON", "invalid requests", "invalid limits", "duplicate runner"} {
		t.Run(scenario, func(t *testing.T) {
			a, api, handle, _ := resourceResizeFixture(t)
			ctx := corruptResourceInspectionFixture(t, scenario, a, api, &handle)
			if _, err := a.InspectDevelopmentResources(ctx, handle); err == nil {
				t.Fatal("invalid observed development resource accepted")
			}
		})
	}
}

func corruptResourceInspectionFixture(t *testing.T, scenario string, a *Adapter, api *fencingAPI, handle *sandbox.Handle) context.Context {
	t.Helper()
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	podSpec := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
	runner := podSpec["containers"].([]any)[0].(map[string]any)
	volumes := podSpec["volumes"].([]any)
	switch scenario {
	case "foreign handle":
		handle.ProviderID = "foreign"
	case "missing CR":
		delete(api.objects, a.sandboxResourcePath(handle.Properties["sandbox"]))
	case "foreign owner":
		delete(object["metadata"].(map[string]any)["labels"].(map[string]any), "fusion.io/user-id")
	case "stale lifecycle":
		_ = fenceDevelopmentOperation(t, a, *handle, 41)
		return operationContext(t, 40)
	case "missing PVC":
		delete(api.objects, a.coreResourcePath("persistentvolumeclaims", "dev-owner"))
	case "volume without PVC":
		delete(volumes[0].(map[string]any), "persistentVolumeClaim")
	case "different home claim":
		volumes[1].(map[string]any)["persistentVolumeClaim"].(map[string]any)["claimName"] = "other-pvc"
	case "broken runtime":
		runner["image"] = "untrusted:latest"
	case "invalid resource JSON":
		runner["resources"] = map[string]any{"requests": map[string]any{"cpu": 2, "memory": "4Gi"}, "limits": map[string]any{"cpu": "2", "memory": "4Gi"}}
	case "invalid requests":
		runner["resources"].(map[string]any)["requests"].(map[string]string)["cpu"] = "bad"
	case "invalid limits":
		runner["resources"].(map[string]any)["limits"].(map[string]string)["memory"] = "4GB"
	case "duplicate runner":
		podSpec["containers"] = append(podSpec["containers"].([]any), runner)
	}
	return t.Context()
}

func TestDevelopmentResourceInspectAcceptsSingleWorkspacePVCWithSubPathMounts(t *testing.T) {
	a, api, handle, source := resourceResizeFixture(t)
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	podSpec := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
	runner := podSpec["containers"].([]any)[0].(map[string]any)
	podSpec["volumes"] = []any{
		map[string]any{"name": "workspace", "persistentVolumeClaim": map[string]any{"claimName": "dev-owner"}},
	}
	runner["volumeMounts"] = []any{
		map[string]any{"name": "workspace", "mountPath": "/workspace", "subPath": "workspace"},
		map[string]any{"name": "workspace", "mountPath": "/home/fusion", "subPath": "fusion"},
	}
	got, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil || !sameDevelopmentResources(got.Resources, source) || got.WorkspaceReference != "dev-owner" {
		t.Fatalf("expected single workspace PVC with subPath mounts to pass, got %+v err=%v", got, err)
	}
	runner["volumeMounts"] = []any{
		map[string]any{"name": "workspace", "mountPath": "/workspace", "subPath": "workspace"},
	}
	if _, err := a.InspectDevelopmentResources(t.Context(), handle); err == nil {
		t.Fatal("expected inspection without /home/fusion mount to fail")
	}
}

func TestDevelopmentResizeRejectsUncertainReadback(t *testing.T) {
	for _, scenario := range []string{"missing CR", "lost lifecycle fence", "missing PVC", "mixed image", "malformed resources"} {
		t.Run(scenario, func(t *testing.T) {
			a, api, handle, _ := resourceResizeFixture(t)
			ctx := t.Context()
			if scenario == "lost lifecycle fence" {
				ctx = fenceDevelopmentOperation(t, a, handle, 51)
			}
			from, err := a.InspectDevelopmentResources(ctx, handle)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPatch {
					api.serve(w, r)
					return
				}
				captured := httptest.NewRecorder()
				api.serve(captured, r)
				if captured.Code != http.StatusOK {
					t.Errorf("patch status=%d", captured.Code)
				}
				corruptResourceReadback(scenario, a, api, handle)
				http.Error(w, "response uncertain", http.StatusGatewayTimeout)
			}))
			t.Cleanup(server.Close)
			a.apiURL, _ = url.Parse(server.URL)
			if err := a.ResizeDevelopmentResources(ctx, handle, from, increasedDevelopmentResources()); err == nil {
				t.Fatal("ambiguous or corrupt readback accepted")
			}
		})
	}
}

func corruptResourceReadback(scenario string, a *Adapter, api *fencingAPI, handle sandbox.Handle) {
	api.mu.Lock()
	defer api.mu.Unlock()
	path := a.sandboxResourcePath(handle.Properties["sandbox"])
	object := api.objects[path]
	switch scenario {
	case "missing CR":
		delete(api.objects, path)
	case "lost lifecycle fence":
		object["metadata"].(map[string]any)["annotations"].(map[string]any)[lifecycleVersionKey] = "52"
	case "missing PVC":
		delete(api.objects, a.coreResourcePath("persistentvolumeclaims", "dev-owner"))
	case "mixed image":
		object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)["image"] = runtimeTestImage("b")
	case "malformed resources":
		runner := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
		runner["resources"].(map[string]any)["requests"].(map[string]any)["cpu"] = "bad"
	}
}
