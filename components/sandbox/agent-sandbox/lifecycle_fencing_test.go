package agentsandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type fencingAPI struct {
	mu        sync.Mutex
	objects   map[string]map[string]any
	before    func(string, string, map[string]any)
	mutations int
}

func (api *fencingAPI) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Body != nil && r.Method != http.MethodGet {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if api.before != nil {
		api.before(r.Method, r.URL.Path, body)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost {
		metadata := body["metadata"].(map[string]any)
		path := r.URL.Path + "/" + metadata["name"].(string)
		if api.objects[path] != nil {
			http.Error(w, "exists", http.StatusConflict)
			return
		}
		metadata["uid"], metadata["resourceVersion"] = "created-"+metadata["name"].(string), "1"
		api.objects[path] = body
		api.mutations++
		_, _ = w.Write([]byte(`{}`))
		return
	}
	object := api.objects[r.URL.Path]
	if strings.HasSuffix(r.URL.Path, "/pods") {
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		return
	}
	if object == nil {
		http.Error(w, "missing", http.StatusNotFound)
		return
	}
	metadata := object["metadata"].(map[string]any)
	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(object)
	case http.MethodPatch:
		condition := body["metadata"].(map[string]any)
		if condition["resourceVersion"] != metadata["resourceVersion"] {
			http.Error(w, "stale resourceVersion", http.StatusConflict)
			return
		}
		mergeFencingObject(object, body)
		version, _ := strconv.Atoi(metadata["resourceVersion"].(string))
		metadata["resourceVersion"] = strconv.Itoa(version + 1)
		api.mutations++
		_, _ = w.Write([]byte(`{}`))
	case http.MethodDelete:
		condition := body["preconditions"].(map[string]any)
		if condition["uid"] != metadata["uid"] || condition["resourceVersion"] != metadata["resourceVersion"] {
			http.Error(w, "stale deletion preconditions", http.StatusConflict)
			return
		}
		delete(api.objects, r.URL.Path)
		api.mutations++
		_, _ = w.Write([]byte(`{}`))
	}
}

func mergeFencingObject(target, patch map[string]any) {
	for key, value := range patch {
		if nested, ok := value.(map[string]any); ok {
			current, ok := target[key].(map[string]any)
			if !ok {
				current = map[string]any{}
				target[key] = current
			}
			mergeFencingObject(current, nested)
		} else {
			target[key] = value
		}
	}
}

func newFencingFixture(t *testing.T) (*Adapter, *fencingAPI, sandbox.Handle, string) {
	t.Helper()
	handle := testHandle()
	handle.TaskID, handle.SpecDigest = "dev-owner", "sha256:base-spec"
	handle.PublicTaskID, handle.Properties["accessService"] = "development:owner", "true"
	api := &fencingAPI{objects: map[string]map[string]any{}}
	server := httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(server.Close)
	adapter := newAdapter(t, server.URL)
	name, pvc := handle.Properties["sandbox"], "dev-owner"
	paths := []string{adapter.sandboxResourcePath(name), adapter.coreResourcePath("secrets", name), adapter.coreResourcePath("services", name), adapter.networkPolicyPath(name), adapter.coreResourcePath("persistentvolumeclaims", pvc)}
	for i, path := range paths {
		api.objects[path] = map[string]any{"metadata": map[string]any{"name": name, "uid": fmt.Sprintf("uid-%d", i), "resourceVersion": "1", "labels": map[string]any{managedByLabel: "fusion", installationIDLabel: "fusion-local", taskIDLabel: handle.TaskID, "fusion.io/user-id": "owner"}, "annotations": map[string]any{"fusion.io/spec-digest": string(handle.SpecDigest)}}, "spec": map[string]any{"operatingMode": "Suspended"}}
	}
	return adapter, api, handle, pvc
}

func operationContext(t *testing.T, version uint64) context.Context {
	t.Helper()
	return sandbox.WithLifecycleOperation(t.Context(), version, func(context.Context) error { return nil })
}

func TestLifecycleFencingRejectsOldCallbacksAndUnversionedAccess(t *testing.T) {
	adapter, api, handle, pvc := newFencingFixture(t)
	old, current := operationContext(t, 10), operationContext(t, 11)
	for _, ctx := range []context.Context{old, current, current} {
		if err := adapter.FenceLifecycleOperation(ctx, handle, pvc, "uid-4"); err != nil {
			t.Fatal(err)
		}
	}
	if err := adapter.Start(current, handle); err != nil {
		t.Fatal(err)
	}
	before := api.mutationCount()
	retire, cancel := context.WithTimeout(old, time.Second)
	defer cancel()
	operations := []func() error{
		func() error { return adapter.Start(old, handle) },
		func() error { return adapter.Stop(context.WithoutCancel(old), handle) },
		func() error { return adapter.RetireRuntime(retire, handle) },
		func() error { return adapter.Delete(old, handle) },
		func() error { return adapter.DeletePersistentWorkspace(old, pvc, "uid-4") },
		func() error { return adapter.FenceLifecycleOperation(old, handle, pvc, "uid-4") },
		func() error { return adapter.Stop(t.Context(), handle) },
		func() error { return adapter.Start(t.Context(), handle) },
		func() error { return adapter.Delete(t.Context(), handle) },
	}
	for _, action := range operations {
		if err := action(); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
			t.Fatalf("old callback accepted: %v", err)
		}
	}
	if api.mutationCount() != before {
		t.Fatal("rejected callbacks changed provider resources")
	}
	if err := adapter.Stop(current, handle); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Delete(current, handle); err != nil {
		t.Fatal(err)
	}
	if err := adapter.DeletePersistentWorkspace(current, pvc, "uid-4"); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleFencingRejectsInFlightWritesAfterTakeover(t *testing.T) {
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			adapter, api, handle, pvc := newFencingFixture(t)
			old, current := operationContext(t, 10), operationContext(t, 11)
			if err := adapter.FenceLifecycleOperation(old, handle, pvc, "uid-4"); err != nil {
				t.Fatal(err)
			}
			blocked, resume := make(chan struct{}), make(chan struct{})
			var once sync.Once
			api.before = func(m, path string, body map[string]any) {
				if m == method && path == adapter.sandboxResourcePath(handle.Properties["sandbox"]) && (m == http.MethodDelete || body["spec"] != nil) {
					once.Do(func() { close(blocked); <-resume })
				}
			}
			result := make(chan error, 1)
			go func() {
				if method == http.MethodDelete {
					result <- adapter.Delete(old, handle)
				} else {
					result <- adapter.Stop(old, handle)
				}
			}()
			<-blocked
			if err := adapter.FenceLifecycleOperation(current, handle, pvc, "uid-4"); err != nil {
				t.Fatal(err)
			}
			close(resume)
			if err := <-result; !isConflict(err) {
				t.Fatalf("in-flight stale write not rejected by CAS: %v", err)
			}
			if err := adapter.Start(current, handle); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func (api *fencingAPI) mutationCount() int {
	api.mu.Lock()
	defer api.mu.Unlock()
	return api.mutations
}

func TestLifecycleFencingPreservesSnapshotAndGuardsMetadataPatches(t *testing.T) {
	adapter, api, handle, pvc := newFencingFixture(t)
	ctx := operationContext(t, 20)
	if err := adapter.FenceLifecycleOperation(ctx, handle, pvc, "uid-4"); err != nil {
		t.Fatal(err)
	}
	path := adapter.sandboxResourcePath(handle.Properties["sandbox"])
	stale := map[string]any{"metadata": map[string]string{"resourceVersion": "1"}, "spec": map[string]string{"operatingMode": "Running"}}
	if err := adapter.patch(ctx, path, stale); !isConflict(err) {
		t.Fatalf("stale caller snapshot was refreshed: %v", err)
	}
	if err := adapter.Bind(ctx, handle, "public-current", "workspace-current"); err != nil {
		t.Fatal(err)
	}
	if api.mutationCount() != 6 {
		t.Fatal("metadata-only write did not use a valid CAS")
	}
	if err := adapter.fencedPatch(ctx, path, "invalid"); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatal(err)
	}
	if err := adapter.fencedPatch(ctx, path, map[string]any{"metadata": "invalid"}); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatal(err)
	}
}

func TestLifecycleFencingRetriesControllerConflictsAndRejectsBadOwnership(t *testing.T) {
	for _, faults := range []int{2, 3} {
		t.Run(strconv.Itoa(faults), func(t *testing.T) {
			adapter, api, handle, pvc := newFencingFixture(t)
			remaining := faults
			api.before = func(method, path string, _ map[string]any) {
				api.mu.Lock()
				defer api.mu.Unlock()
				if method == http.MethodPatch && remaining > 0 {
					metadata := api.objects[path]["metadata"].(map[string]any)
					version, _ := strconv.Atoi(metadata["resourceVersion"].(string))
					metadata["resourceVersion"] = strconv.Itoa(version + 1)
					remaining--
				}
			}
			err := adapter.FenceLifecycleOperation(operationContext(t, 20), handle, pvc, "uid-4")
			if faults == 2 && err != nil || faults == 3 && !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
				t.Fatalf("conflict recovery: %v", err)
			}
		})
	}
	for _, field := range []string{"uid", "resourceVersion", "labels", "annotations"} {
		t.Run(field, func(t *testing.T) {
			adapter, api, handle, pvc := newFencingFixture(t)
			metadata := api.objects[adapter.sandboxResourcePath(handle.Properties["sandbox"])]["metadata"].(map[string]any)
			switch field {
			case "labels":
				metadata["labels"].(map[string]any)[installationIDLabel] = "another-installation"
			case "annotations":
				metadata["annotations"].(map[string]any)[lifecycleVersionKey] = "corrupt-version"
			default:
				metadata[field] = ""
			}
			if err := adapter.FenceLifecycleOperation(operationContext(t, 20), handle, pvc, "uid-4"); !errors.Is(err, sandbox.ErrLifecycleSuperseded) || api.mutationCount() != 0 {
				t.Fatalf("invalid resource accepted: %v", err)
			}
		})
	}
}

func TestLifecycleFencingDoesNotClaimOrDeleteReplacedPVC(t *testing.T) {
	adapter, api, handle, pvc := newFencingFixture(t)
	path := adapter.coreResourcePath("persistentvolumeclaims", pvc)
	metadata := api.objects[path]["metadata"].(map[string]any)
	metadata["uid"] = "replacement-uid"
	ctx := operationContext(t, 20)
	if err := adapter.FenceLifecycleOperation(ctx, handle, pvc, "uid-4"); err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	version := metadata["annotations"].(map[string]any)[lifecycleVersionKey]
	api.mu.Unlock()
	if version != nil {
		t.Fatal("replacement PVC was claimed")
	}
	if err := adapter.Stop(ctx, handle); err != nil {
		t.Fatal(err)
	}
	if err := adapter.DeletePersistentWorkspace(ctx, pvc, "uid-4"); err == nil {
		t.Fatal("replacement PVC was deleted")
	}
}

func TestLifecycleFencingChecksUpgradeBeforeIdempotentTargetSuccess(t *testing.T) {
	adapter, api, handle, pvc := newFencingFixture(t)
	old, current := operationContext(t, 20), operationContext(t, 21)
	image := "registry.example/dev@sha256:" + strings.Repeat("a", 64)
	api.objects[adapter.sandboxResourcePath(handle.Properties["sandbox"])]["spec"].(map[string]any)["podTemplate"] = map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "runner", "image": image, "securityContext": map[string]any{"seccompProfile": map[string]any{"type": "RuntimeDefault"}}}}, "initContainers": []any{map[string]any{"name": "development-home-init", "image": image, "securityContext": map[string]any{"seccompProfile": map[string]any{"type": "RuntimeDefault"}}}}}}
	if err := adapter.FenceLifecycleOperation(current, handle, pvc, "uid-4"); err != nil {
		t.Fatal(err)
	}
	from := sandbox.DevelopmentRuntimeImages{RuntimeIsolationRevision: "RuntimeDefault", RunnerImage: image, HomeInitImage: image, ResourceUID: "uid-0"}
	if err := adapter.UpgradeDevelopmentRuntime(old, handle, from, image); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatalf("old upgrade returned idempotent success: %v", err)
	}
	newImage := "registry.example/dev@sha256:" + strings.Repeat("b", 64)
	if err := adapter.UpgradeDevelopmentRuntime(current, handle, from, newImage); err != nil {
		t.Fatal(err)
	}
	if err := adapter.UpgradeDevelopmentRuntime(current, handle, from, newImage); err != nil {
		t.Fatal(err)
	}
}

func TestVersionedCreationStampsResourcesAndAdoptsInterruptedAttempt(t *testing.T) {
	api := &fencingAPI{objects: map[string]map[string]any{}}
	server := httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(server.Close)
	adapter := newAdapter(t, server.URL)
	old, current := operationContext(t, 40), operationContext(t, 41)
	handle, err := adapter.Create(old, agentRunSpec())
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := adapter.Create(current, agentRunSpec())
	if err != nil || handle.ID != repeated.ID {
		t.Fatalf("interrupted creation adoption: %v", err)
	}
	api.mu.Lock()
	for path, object := range api.objects {
		annotations := object["metadata"].(map[string]any)["annotations"].(map[string]any)
		if annotations[lifecycleVersionKey] != "41" || annotations["fusion.io/spec-digest"] == "" {
			t.Errorf("resource lost version/spec fence: %s %+v", path, annotations)
		}
	}
	api.mu.Unlock()
	if _, err := adapter.Create(old, agentRunSpec()); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatalf("old creation retry accepted: %v", err)
	}
}
