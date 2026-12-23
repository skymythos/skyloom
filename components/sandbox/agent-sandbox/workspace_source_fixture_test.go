package agentsandbox

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type workspaceSourceAPI struct {
	*fencingAPI
	fail func(http.ResponseWriter, *http.Request) bool
}

func (api *workspaceSourceAPI) serveSource(w http.ResponseWriter, r *http.Request) {
	if api.fail != nil && api.fail(w, r) {
		return
	}
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pods") {
		api.mu.Lock()
		defer api.mu.Unlock()
		var items []any
		for key, object := range api.objects {
			if strings.Contains(key, "/pods/") {
				items = append(items, object)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		return
	}
	api.serve(w, r)
}

func newWorkspaceSourceAPI(t *testing.T) (*Adapter, *workspaceSourceAPI) {
	t.Helper()
	api := &workspaceSourceAPI{fencingAPI: &fencingAPI{objects: map[string]map[string]any{}}}
	api.before = func(method, path string, body map[string]any) {
		if method != http.MethodPost {
			return
		}
		body["metadata"].(map[string]any)["creationTimestamp"] = "2026-10-15T00:00:00Z"
		if strings.HasSuffix(path, "/persistentvolumeclaims") {
			spec := body["spec"].(map[string]any)
			spec["volumeMode"] = "Filesystem"
		}
	}
	server := httptest.NewServer(http.HandlerFunc(api.serveSource))
	t.Cleanup(server.Close)
	adapter, err := New(Config{APIURL: server.URL, Namespace: "fusion", InstallationID: "fusion-local", ProviderInstanceID: "provider-a", DefaultImage: "runner:v1", WorkspaceSourceCSIDrivers: []string{"test.csi.example"}, WorkspaceSourceRunnerImages: []string{"registry.example/runner@sha256:" + strings.Repeat("a", 64)}})
	if err != nil {
		t.Fatal(err)
	}
	return adapter, api
}

func sourceWorkspaceInput() sandbox.PersistentWorkspace {
	return sandbox.PersistentWorkspace{Reference: "claim-a", BootstrapOwnerID: "user-a", BootstrapEnvironmentID: "environment-a"}
}

func sourceTestSpec(workspace sandbox.PersistentWorkspace) sandbox.SandboxSpec {
	return sandbox.SandboxSpec{Purpose: sandbox.PurposeDevelopment, InstallationID: "fusion-local", SandboxID: "dev-a", TaskID: "dev-a", OwnerID: "user-a", RuntimeRevision: 1, TemplateRef: "dev@1", RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap}, PersistentWorkspace: &workspace,
		Bootstrap: sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Image: "registry.example/runner@sha256:" + strings.Repeat("a", 64), Command: []string{"/app/fusion-harness", "sandbox"}}, Network: sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll}, Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: time.Minute}}}
}

func newBoundWorkspaceSource(t *testing.T) (*Adapter, *workspaceSourceAPI, sandbox.Handle, source.Record) {
	t.Helper()
	adapter, api := newWorkspaceSourceAPI(t)
	workspace := sourceWorkspaceInput()
	status, err := adapter.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil || status.Bootstrap == nil {
		t.Fatalf("ensure: %v %+v", err, status)
	}
	workspace.BootstrapNonce = status.Bootstrap.Nonce
	handle, err := adapter.Create(t.Context(), sourceTestSpec(workspace))
	if err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	claim := api.objects[adapter.coreResourcePath("persistentvolumeclaims", workspace.Reference)]
	claim["spec"].(map[string]any)["volumeName"] = "pv-a"
	claim["spec"].(map[string]any)["storageClassName"] = "class-a"
	claim["status"] = map[string]any{"phase": "Bound"}
	metadata := claim["metadata"].(map[string]any)
	var record source.Record
	if err := json.Unmarshal([]byte(metadata["annotations"].(map[string]any)[source.AnnotationKey].(string)), &record); err != nil {
		t.Fatal(err)
	}
	api.objects["/api/v1/persistentvolumes/pv-a"] = map[string]any{"metadata": map[string]any{"name": "pv-a", "uid": "pv-uid", "creationTimestamp": "2026-10-15T00:00:01Z", "annotations": map[string]any{"pv.kubernetes.io/provisioned-by": "test.csi.example"}}, "spec": map[string]any{"csi": map[string]any{"driver": "test.csi.example", "volumeHandle": "opaque-handle"}, "claimRef": map[string]any{"name": "claim-a", "namespace": "fusion", "uid": metadata["uid"]}, "storageClassName": "class-a", "persistentVolumeReclaimPolicy": "Delete"}}
	api.objects["/apis/storage.k8s.io/v1/storageclasses/class-a"] = map[string]any{"metadata": map[string]any{"name": "class-a", "uid": "class-uid"}, "provisioner": "test.csi.example", "volumeBindingMode": "WaitForFirstConsumer"}
	resource := api.objects[adapter.sandboxResourcePath(handle.Properties["sandbox"])]
	pod := sourceCloneMap(t, resource["spec"].(map[string]any)["podTemplate"].(map[string]any))
	podMetadata := pod["metadata"].(map[string]any)
	podMetadata["name"], podMetadata["uid"] = "pod-a", "pod-uid-a"
	podMetadata["ownerReferences"] = []any{map[string]any{"uid": record.Binding.SandboxUID, "controller": true}}
	pod["spec"].(map[string]any)["nodeName"] = "node-a"
	pod["status"] = map[string]any{"initContainerStatuses": []any{map[string]any{"name": source.InitContainerName, "restartCount": 0, "state": map[string]any{"running": map[string]any{"startedAt": "2026-10-15T00:00:02Z"}}}}}
	api.objects[adapter.coreResourcePath("pods", "pod-a")] = pod
	return adapter, api, handle, record
}

func sourceCloneMap(t *testing.T, value map[string]any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var copy map[string]any
	if err := json.Unmarshal(encoded, &copy); err != nil {
		t.Fatal(err)
	}
	return copy
}

func sourceReadResource(t *testing.T, a *Adapter, handle sandbox.Handle) sandboxRead {
	t.Helper()
	var resource sandboxRead
	if err := a.get(t.Context(), a.sandboxResourcePath(handle.Properties["sandbox"]), &resource); err != nil {
		t.Fatal(err)
	}
	return resource
}

func sourceResult(t *testing.T, a *Adapter, api *workspaceSourceAPI, nonce string) source.Result {
	t.Helper()
	api.mu.Lock()
	defer api.mu.Unlock()
	object := api.objects[a.coreResourcePath("configmaps", source.ConfigMapPrefix+nonce[:40])]
	if object == nil {
		t.Fatal("no source result")
	}
	var result source.Result
	value := object["data"].(map[string]any)[source.ProviderDataKey].(string)
	if err := json.Unmarshal([]byte(value), &result); err != nil {
		t.Fatal(err)
	}
	return result
}
