package agentsandbox

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func newLocalWorkspaceSource(t *testing.T) (*Adapter, *workspaceSourceAPI, sandbox.Handle, source.Record) {
	t.Helper()
	a, api, handle, record := newBoundWorkspaceSource(t)
	a.workspaceSourceLocalProvisioners = []string{"rancher.io/local-path"}
	a.workspaceSourceLocalStorageRoot = "/var/lib/rancher/k3s/storage"
	api.mu.Lock()
	defer api.mu.Unlock()
	spec := sourcePVSpec(api)
	delete(spec, "csi")
	spec["local"] = map[string]any{"path": a.workspaceSourceLocalStorageRoot + "/pvc-" + record.Binding.PVCUID + "_fusion_claim-a"}
	spec["volumeMode"], spec["accessModes"] = "Filesystem", []string{"ReadWriteOnce"}
	spec["nodeAffinity"] = map[string]any{"required": map[string]any{"nodeSelectorTerms": []any{map[string]any{"matchExpressions": []any{map[string]any{"key": "kubernetes.io/hostname", "operator": "In", "values": []string{"node-a"}}}}}}}
	annotations := api.objects["/api/v1/persistentvolumes/pv-a"]["metadata"].(map[string]any)["annotations"].(map[string]any)
	annotations["pv.kubernetes.io/provisioned-by"] = "rancher.io/local-path"
	annotations["local.path.provisioner/selected-node"] = "node-a"
	api.objects["/apis/storage.k8s.io/v1/storageclasses/class-a"]["provisioner"] = "rancher.io/local-path"
	api.objects["/api/v1/nodes/node-a"] = map[string]any{"metadata": map[string]any{"name": "node-a", "uid": "node-uid-a", "labels": map[string]any{"kubernetes.io/hostname": "node-a"}}}
	return a, api, handle, record
}

func TestLocalWorkspaceSourcePublishesBoundNodeAndDigest(t *testing.T) {
	a, api, handle, record := newLocalWorkspaceSource(t)
	// A Pod using another claim is harmless even when returned by the namespace list.
	api.mu.Lock()
	api.objects[a.coreResourcePath("pods", "unrelated")] = map[string]any{"metadata": map[string]any{"name": "unrelated", "uid": "unrelated"}, "spec": map[string]any{"volumes": []any{map[string]any{"persistentVolumeClaim": map[string]any{"claimName": "other"}}}}}
	api.mu.Unlock()
	if _, err := a.Get(t.Context(), handle); err != nil {
		t.Fatal(err)
	}
	result := sourceResult(t, a, api, record.Binding.Nonce)
	if result.Status != "ready" || !result.Volume.Valid() || result.Volume.Local.NodeUID != "node-uid-a" || result.Volume.CSIDriver != "" {
		t.Fatalf("local proof: %+v", result)
	}
	raw, err := json.Marshal(result)
	if err != nil || strings.Contains(string(raw), a.workspaceSourceLocalStorageRoot) {
		t.Fatal("host path leaked", err)
	}
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	api.objects["/api/v1/nodes/node-a"]["metadata"].(map[string]any)["uid"] = "replacement"
	api.mu.Unlock()
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err == nil {
		t.Fatal("node replacement reused source")
	}
}

func TestLocalWorkspaceSourceRejectsUnsafeStorage(t *testing.T) {
	cases := []sourceScenario{
		{"unconfigured", func(a *Adapter, _ *workspaceSourceAPI) { a.workspaceSourceLocalProvisioners = nil }},
		{"missing-root", func(a *Adapter, _ *workspaceSourceAPI) { a.workspaceSourceLocalStorageRoot = "" }},
		{"noncanonical-root", func(a *Adapter, _ *workspaceSourceAPI) { a.workspaceSourceLocalStorageRoot += "/../storage" }},
		{"root-directory", func(a *Adapter, _ *workspaceSourceAPI) { a.workspaceSourceLocalStorageRoot = "/" }},
		{"unknown-provisioner", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/apis/storage.k8s.io/v1/storageclasses/class-a"]["provisioner"] = "other"
		}},
		{"mixed-csi", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["csi"] = map[string]any{"driver": "rancher.io/local-path", "volumeHandle": "fake"}
		}},
		{"mixed-hostpath", func(_ *Adapter, api *workspaceSourceAPI) { sourcePVSpec(api)["hostPath"] = map[string]any{"path": "/"} }},
		{"unknown-source", func(_ *Adapter, api *workspaceSourceAPI) { sourcePVSpec(api)["futureVolume"] = map[string]any{} }},
		{"wrong-path", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["local"].(map[string]any)["path"] = "/var/lib/rancher/k3s/storage/old"
		}},
		{"path-traversal", func(_ *Adapter, api *workspaceSourceAPI) {
			p := sourcePVSpec(api)["local"].(map[string]any)
			p["path"] = p["path"].(string) + "/../old"
		}},
		{"wrong-uid", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["claimRef"].(map[string]any)["uid"] = "old"
		}},
		{"missing-pv-uid", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/api/v1/persistentvolumes/pv-a"]["metadata"].(map[string]any)["uid"] = ""
		}},
		{"missing-class-uid", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/apis/storage.k8s.io/v1/storageclasses/class-a"]["metadata"].(map[string]any)["uid"] = ""
		}},
		{"old-volume", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/api/v1/persistentvolumes/pv-a"]["metadata"].(map[string]any)["creationTimestamp"] = "2020-01-01T00:00:00Z"
		}},
		{"retained", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["persistentVolumeReclaimPolicy"] = "Retain"
		}},
		{"block", func(_ *Adapter, api *workspaceSourceAPI) { sourcePVSpec(api)["volumeMode"] = "Block" }},
		{"shared", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["accessModes"] = []string{"ReadWriteMany"}
		}},
		{"restore", func(a *Adapter, api *workspaceSourceAPI) {
			sourceClaimSpec(a, api)["dataSource"] = map[string]any{"name": "old"}
		}},
		{"immediate", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/apis/storage.k8s.io/v1/storageclasses/class-a"]["volumeBindingMode"] = "Immediate"
		}},
	}
	runLocalSourceRejections(t, cases)
}

func TestLocalWorkspaceSourceRejectsUnsafeNodeOrConsumers(t *testing.T) {
	cases := []sourceScenario{
		{"no-affinity", func(_ *Adapter, api *workspaceSourceAPI) { delete(sourcePVSpec(api), "nodeAffinity") }},
		{"wrong-node", func(a *Adapter, api *workspaceSourceAPI) { sourcePodSpec(a, api)["nodeName"] = "node-b" }},
		{"wrong-selection", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/api/v1/persistentvolumes/pv-a"]["metadata"].(map[string]any)["annotations"].(map[string]any)["local.path.provisioner/selected-node"] = "node-b"
		}},
		{"node-uid-missing", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/api/v1/nodes/node-a"]["metadata"].(map[string]any)["uid"] = ""
		}},
		{"node-label-mismatch", func(_ *Adapter, api *workspaceSourceAPI) {
			api.objects["/api/v1/nodes/node-a"]["metadata"].(map[string]any)["labels"] = map[string]any{}
		}},
		{"node-unreadable", func(_ *Adapter, api *workspaceSourceAPI) { delete(api.objects, "/api/v1/nodes/node-a") }},
		{"other-consumer", func(a *Adapter, api *workspaceSourceAPI) {
			other := sourceCloneMap(t, sourcePodObject(a, api))
			meta := other["metadata"].(map[string]any)
			meta["name"], meta["uid"] = "other", "other"
			delete(meta, "ownerReferences")
			delete(meta, "labels")
			api.objects[a.coreResourcePath("pods", "other")] = other
		}},
		{"writer-started", func(a *Adapter, api *workspaceSourceAPI) {
			sourcePodObject(a, api)["status"].(map[string]any)["containerStatuses"] = []any{map[string]any{"name": "runner", "state": map[string]any{"running": map[string]any{}}}}
		}},
		{"init-restarted", func(a *Adapter, api *workspaceSourceAPI) {
			sourcePodObject(a, api)["status"].(map[string]any)["initContainerStatuses"].([]any)[0].(map[string]any)["restartCount"] = 1
		}},
	}
	runLocalSourceRejections(t, cases)
}

func runLocalSourceRejections(t *testing.T, cases []sourceScenario) {
	t.Helper()
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			a, api, handle, record := newLocalWorkspaceSource(t)
			api.mu.Lock()
			test.mutate(a, api)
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
				t.Fatalf("unsafe local proof: %+v", result)
			}
		})
	}
}

func TestLocalWorkspaceSourceNamespaceReadMustSucceed(t *testing.T) {
	a, api, handle, _ := newLocalWorkspaceSource(t)
	api.fail = func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/pods") && r.URL.RawQuery == "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return true
		}
		return false
	}
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err == nil {
		t.Fatal("failed namespace observation accepted")
	}
}
