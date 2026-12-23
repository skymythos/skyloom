package agentsandbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func resourceResizeFixture(t *testing.T) (*Adapter, *fencingAPI, sandbox.Handle, sandbox.ResourceRequirements) {
	t.Helper()
	a, api, handle := newRuntimeProjectionFixture(t)
	resources := sandbox.ResourceRequirements{
		Requests: map[string]string{"cpu": "2", "memory": "4Gi", "ephemeral-storage": "8Gi"},
		Limits:   map[string]string{"cpu": "2", "memory": "4Gi", "ephemeral-storage": "8Gi"},
	}
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	podSpec := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
	runner := podSpec["containers"].([]any)[0].(map[string]any)
	runner["resources"] = map[string]any{"requests": resources.Requests, "limits": resources.Limits}
	podSpec["volumes"] = []any{
		map[string]any{"name": "workspace", "persistentVolumeClaim": map[string]any{"claimName": "dev-owner"}},
		map[string]any{"name": "home", "persistentVolumeClaim": map[string]any{"claimName": "dev-owner"}},
	}
	pvc := api.objects[a.coreResourcePath("persistentvolumeclaims", "dev-owner")]
	pvc["metadata"].(map[string]any)["name"] = "dev-owner"
	pvc["spec"] = map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "50Gi"}}}
	return a, api, handle, resources
}

func increasedDevelopmentResources() sandbox.ResourceRequirements {
	return sandbox.ResourceRequirements{
		Requests: map[string]string{"cpu": "4000m", "memory": "8192Mi", "ephemeral-storage": "8Gi"},
		Limits:   map[string]string{"cpu": "4", "memory": "8Gi", "ephemeral-storage": "8Gi"},
	}
}

func TestDevelopmentResourcesInspectRunningAndResizeStopped(t *testing.T) {
	a, api, handle, source := resourceResizeFixture(t)
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	object["spec"].(map[string]any)["operatingMode"] = "Running"
	from, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil || !sameDevelopmentResources(from.Resources, source) || from.ResourceUID != "uid-0" {
		t.Fatalf("running inspection: from=%+v err=%v", from, err)
	}
	target := increasedDevelopmentResources()
	before := api.mutationCount()
	if err := a.ResizeDevelopmentResources(t.Context(), handle, from, target); err == nil || api.mutationCount() != before {
		t.Fatalf("running resize accepted: err=%v mutations=%d", err, api.mutationCount()-before)
	}
	object["spec"].(map[string]any)["operatingMode"] = "Suspended"
	if err := a.ResizeDevelopmentResources(t.Context(), handle, from, target); err != nil {
		t.Fatal(err)
	}
	if err := a.ResizeDevelopmentResources(t.Context(), handle, from, target); err != nil {
		t.Fatalf("idempotent retry: %v", err)
	}
	if api.mutationCount() != before+1 {
		t.Fatalf("resize patches=%d, want 1", api.mutationCount()-before)
	}
	actual, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil || !sameDevelopmentResources(actual.Resources, target) || actual.ResourceUID != from.ResourceUID {
		t.Fatalf("observed resources=%+v err=%v", actual, err)
	}
	podSpec := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
	if podSpec["containers"].([]any)[0].(map[string]any)["image"] != runtimeTestImage("a") || len(podSpec["initContainers"].([]any)) != 2 || len(podSpec["volumes"].([]any)) != 2 {
		t.Fatalf("non-resource projection changed: %#v", podSpec)
	}
	if object["metadata"].(map[string]any)["annotations"].(map[string]any)[developmentResourceFenceKey] != developmentResourceFence(from, target) || handle.SpecDigest != "sha256:base-spec" {
		t.Fatal("resource fence or immutable handle spec digest changed")
	}
}

func TestDevelopmentResizeRejectsDowngradeDriftAndMissingFence(t *testing.T) {
	for _, scenario := range []string{"request decrease", "limit decrease", "ephemeral change", "equal requests", "source drift", "unfenced target", "foreign UID", "foreign spec", "missing PVC", "replaced PVC", "changed runtime"} {
		t.Run(scenario, func(t *testing.T) {
			a, api, handle, _ := resourceResizeFixture(t)
			from, err := a.InspectDevelopmentResources(t.Context(), handle)
			if err != nil {
				t.Fatal(err)
			}
			target := increasedDevelopmentResources()
			object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
			runner := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
			switch scenario {
			case "request decrease":
				target.Requests["memory"] = "2Gi"
			case "limit decrease":
				target.Limits["memory"] = "2Gi"
			case "ephemeral change":
				target.Requests["ephemeral-storage"] = "16Gi"
			case "equal requests":
				target.Requests["cpu"], target.Requests["memory"] = "2", "4Gi"
			case "source drift":
				runner["resources"].(map[string]any)["limits"].(map[string]string)["cpu"] = "3"
			case "unfenced target":
				runner["resources"] = map[string]any{"requests": target.Requests, "limits": target.Limits}
			case "foreign UID":
				object["metadata"].(map[string]any)["uid"] = "replaced"
			case "foreign spec":
				object["metadata"].(map[string]any)["annotations"].(map[string]any)["fusion.io/spec-digest"] = "foreign"
			case "missing PVC":
				delete(api.objects, a.coreResourcePath("persistentvolumeclaims", "dev-owner"))
			case "replaced PVC":
				api.objects[a.coreResourcePath("persistentvolumeclaims", "dev-owner")]["metadata"].(map[string]any)["uid"] = "replacement"
			case "changed runtime":
				runner["image"] = runtimeTestImage("b")
			}
			before := api.mutationCount()
			if err := a.ResizeDevelopmentResources(t.Context(), handle, from, target); err == nil || api.mutationCount() != before {
				t.Fatalf("unsafe resize accepted: err=%v mutations=%d", err, api.mutationCount()-before)
			}
		})
	}
}

func TestDevelopmentResizeReadsBackUncertainPatch(t *testing.T) {
	a, api, handle, _ := resourceResizeFixture(t)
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
		http.Error(w, "response uncertain", http.StatusGatewayTimeout)
	}))
	t.Cleanup(server.Close)
	a.apiURL, _ = url.Parse(server.URL)
	from, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ResizeDevelopmentResources(t.Context(), handle, from, increasedDevelopmentResources()); err != nil {
		t.Fatal(err)
	}
}

func TestDevelopmentResizeAcceptsCanonicalKubernetesQuantities(t *testing.T) {
	a, api, handle, _ := resourceResizeFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			api.serve(w, r)
			return
		}
		captured := httptest.NewRecorder()
		api.serve(captured, r)
		api.mu.Lock()
		object := api.objects[r.URL.Path]
		runner := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
		requests := runner["resources"].(map[string]any)["requests"].(map[string]any)
		requests["cpu"], requests["memory"] = "4", "8Gi"
		api.mu.Unlock()
		w.WriteHeader(captured.Code)
	}))
	t.Cleanup(server.Close)
	a.apiURL, _ = url.Parse(server.URL)
	from, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ResizeDevelopmentResources(t.Context(), handle, from, increasedDevelopmentResources()); err != nil {
		t.Fatal(err)
	}
}

func TestDevelopmentResizeCASConflictPreservesSourceForRetry(t *testing.T) {
	a, api, handle, _ := resourceResizeFixture(t)
	from, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	conflict := true
	api.before = func(method, path string, _ map[string]any) {
		if method == http.MethodPatch && conflict {
			api.objects[path]["metadata"].(map[string]any)["resourceVersion"] = "99"
			conflict = false
		}
	}
	target := increasedDevelopmentResources()
	if err := a.ResizeDevelopmentResources(t.Context(), handle, from, target); err == nil {
		t.Fatal("stale CAS write accepted")
	}
	current, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil || !sameDevelopmentResources(current.Resources, from.Resources) {
		t.Fatalf("source changed after conflict: current=%+v err=%v", current, err)
	}
	if err := a.ResizeDevelopmentResources(t.Context(), handle, from, target); err != nil {
		t.Fatalf("journal retry after controller version change: %v", err)
	}
}

func TestDevelopmentResizeRequiresRetiredPodAndCurrentLifecycleFence(t *testing.T) {
	a, api, handle, _ := resourceResizeFixture(t)
	from, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == a.coreResourcePath("pods") {
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"still-running"}}]}`))
			return
		}
		api.serve(w, r)
	}))
	a.apiURL, _ = url.Parse(server.URL)
	if err := a.ResizeDevelopmentResources(t.Context(), handle, from, increasedDevelopmentResources()); err == nil {
		t.Fatal("resize accepted while prior Pod exists")
	}
	server.Close()
	// 重新指向原 fixture 后，旧生命周期调用同样不能写入。
	a, api, handle, _ = resourceResizeFixture(t)
	from, err = a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	old, current := operationContext(t, 10), operationContext(t, 11)
	for _, ctx := range []context.Context{old, current} {
		if err := a.FenceLifecycleOperation(ctx, handle, "dev-owner", "uid-4"); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.ResizeDevelopmentResources(old, handle, from, increasedDevelopmentResources()); err == nil {
		t.Fatal("stale lifecycle resize accepted")
	}
	if err := a.ResizeDevelopmentResources(current, handle, from, increasedDevelopmentResources()); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentDevelopmentResizeKeepsOneProjection(t *testing.T) {
	a, api, handle, _ := resourceResizeFixture(t)
	from, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	target := increasedDevelopmentResources()
	start := make(chan struct{})
	var group sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		group.Go(func() {
			<-start
			results <- a.ResizeDevelopmentResources(t.Context(), handle, from, target)
		})
	}
	close(start)
	group.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent idempotent resize: %v", err)
		}
	}
	if api.mutationCount() != 1 {
		t.Fatalf("mutations=%d, want 1", api.mutationCount())
	}
	observed, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil || !sameDevelopmentResources(observed.Resources, target) {
		t.Fatalf("observed=%+v err=%v", observed, err)
	}
}

func TestDevelopmentResizePatchKeepsInitAndPVC(t *testing.T) {
	a, api, handle, _ := resourceResizeFixture(t)
	from, err := a.InspectDevelopmentResources(t.Context(), handle)
	if err != nil {
		t.Fatal(err)
	}
	var patch map[string]any
	api.before = func(method, _ string, body map[string]any) {
		if method == http.MethodPatch {
			encoded, _ := json.Marshal(body)
			_ = json.Unmarshal(encoded, &patch)
		}
	}
	if err := a.ResizeDevelopmentResources(t.Context(), handle, from, increasedDevelopmentResources()); err != nil {
		t.Fatal(err)
	}
	podSpec := patch["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
	if len(podSpec) != 1 || podSpec["initContainers"] != nil || podSpec["volumes"] != nil {
		t.Fatalf("patch changed non-runner topology: %#v", podSpec)
	}
}

func fenceDevelopmentOperation(t *testing.T, a *Adapter, handle sandbox.Handle, version uint64) context.Context {
	t.Helper()
	ctx := operationContext(t, version)
	if err := a.FenceLifecycleOperation(ctx, handle, "dev-owner", "uid-4"); err != nil {
		t.Fatal(err)
	}
	return ctx
}

// 连续升配和镜像升级分别更新资源、镜像 fence；Start 只恢复运行模式，不重建 PVC。
func TestDevelopmentResizeImageUpgradeResizeAndStart(t *testing.T) {
	a, api, handle, _ := resourceResizeFixture(t)
	path := a.sandboxResourcePath(handle.Properties["sandbox"])
	object := api.objects[path]
	podSpec := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
	podSpec["initContainers"].([]any)[1].(map[string]any)["image"] = runtimeTestImage("c")
	api.before = func(method, path string, patch map[string]any) {
		if method != http.MethodPatch {
			return
		}
		metadata := patch["metadata"].(map[string]any)
		current := api.objects[path]["metadata"].(map[string]any)
		if metadata["uid"] != current["uid"] || metadata["resourceVersion"] != current["resourceVersion"] {
			t.Errorf("unfenced patch: %s metadata=%v", path, metadata)
		}
	}
	resourceCtx := fenceDevelopmentOperation(t, a, handle, 21)
	from, err := a.InspectDevelopmentResources(resourceCtx, handle)
	if err != nil || from.Runtime.RunnerImage != runtimeTestImage("a") || from.Runtime.HomeInitImage != runtimeTestImage("c") {
		t.Fatalf("distinct source images: from=%+v err=%v", from, err)
	}
	first := increasedDevelopmentResources()
	if err := a.ResizeDevelopmentResources(resourceCtx, handle, from, first); err != nil {
		t.Fatal(err)
	}
	imageCtx := fenceDevelopmentOperation(t, a, handle, 22)
	images, err := a.InspectDevelopmentRuntime(imageCtx, handle)
	if err != nil || images.HomeInitImage != runtimeTestImage("c") {
		t.Fatalf("image source=%+v err=%v", images, err)
	}
	if err := a.UpgradeDevelopmentRuntime(imageCtx, handle, images, runtimeTestImage("b")); err != nil {
		t.Fatal(err)
	}
	secondCtx := fenceDevelopmentOperation(t, a, handle, 23)
	secondFrom, err := a.InspectDevelopmentResources(secondCtx, handle)
	if err != nil || !sameDevelopmentResources(secondFrom.Resources, first) || secondFrom.Runtime.RunnerImage != runtimeTestImage("b") || secondFrom.Runtime.HomeInitImage != runtimeTestImage("b") {
		t.Fatalf("post-image source=%+v err=%v", secondFrom, err)
	}
	second := sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "8", "memory": "16Gi", "ephemeral-storage": "8Gi"}, Limits: map[string]string{"cpu": "8", "memory": "16Gi", "ephemeral-storage": "8Gi"}}
	if err := a.ResizeDevelopmentResources(secondCtx, handle, secondFrom, second); err != nil {
		t.Fatal(err)
	}
	startCtx := fenceDevelopmentOperation(t, a, handle, 24)
	if err := a.Start(startCtx, handle); err != nil {
		t.Fatal(err)
	}
	assertDevelopmentResizeChain(t, a, api, handle, secondFrom, second)
}

func assertDevelopmentResizeChain(t *testing.T, a *Adapter, api *fencingAPI, handle sandbox.Handle, secondFrom sandbox.DevelopmentResourceSnapshot, second sandbox.ResourceRequirements) {
	t.Helper()
	var observed sandboxRead
	if err := a.get(t.Context(), a.sandboxResourcePath(handle.Properties["sandbox"]), &observed); err != nil {
		t.Fatal(err)
	}
	resources, resourceErr := inspectDevelopmentResources(observed)
	images, imageErr := inspectRuntimeProjection(observed)
	if resourceErr != nil || imageErr != nil || !sameDevelopmentResources(resources, second) || images.RunnerImage != runtimeTestImage("b") || images.HomeInitImage != runtimeTestImage("b") {
		t.Fatalf("final projection resources=%+v images=%+v resourceErr=%v imageErr=%v", resources, images, resourceErr, imageErr)
	}
	if observed.Spec.OperatingMode != "Running" || observed.Metadata.UID != secondFrom.ResourceUID || observed.Metadata.Annotations["fusion.io/spec-digest"] != string(handle.SpecDigest) || observed.Metadata.Annotations[developmentResourceFenceKey] != developmentResourceFence(secondFrom, second) || observed.Metadata.Annotations[runtimeImageFenceKey] != a.developmentRuntimeFence(runtimeTestImage("b")) {
		t.Fatalf("final mode or fences: mode=%s metadata=%+v", observed.Spec.OperatingMode, observed.Metadata)
	}
	workspace, err := a.GetPersistentWorkspace(t.Context(), secondFrom.WorkspaceReference)
	if err != nil || workspace.Identity != secondFrom.WorkspaceIdentity {
		t.Fatalf("PVC identity changed: workspace=%+v err=%v", workspace, err)
	}
	status, err := a.Get(t.Context(), handle)
	if err != nil || status.Ready || status.Phase != sandbox.PhasePending {
		t.Fatalf("start must await controller readiness: status=%+v err=%v", status, err)
	}
	api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]["status"] = map[string]any{"podIPs": []any{"10.0.0.4"}, "conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}
	status, err = a.Get(t.Context(), handle)
	if err != nil || !status.Ready || status.Phase != sandbox.PhaseRunning {
		t.Fatalf("controller-ready development runtime: status=%+v err=%v", status, err)
	}
}
