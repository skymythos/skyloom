package agentsandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func newNASWorkspaceSource(t *testing.T) (*Adapter, *workspaceSourceAPI, sandbox.Handle, source.Record) {
	t.Helper()
	a, api, handle, record := newBoundWorkspaceSource(t)
	a.workspaceSourceCSIDrivers = []string{"nasplugin.csi.alibabacloud.com"}
	api.mu.Lock()
	defer api.mu.Unlock()
	spec := sourcePVSpec(api)
	spec["persistentVolumeReclaimPolicy"] = "Retain"
	spec["volumeMode"], spec["accessModes"] = "Filesystem", []string{"ReadWriteOnce"}
	spec["csi"] = map[string]any{"driver": "nasplugin.csi.alibabacloud.com", "fsType": "nas", "volumeHandle": "nas-" + record.Binding.PVCUID, "volumeAttributes": map[string]any{"server": "nas.example.com", "path": "/fusion/nas-" + record.Binding.PVCUID, "volumeAs": "subpath"}}
	sourcePVMetadata(api)["annotations"].(map[string]any)["pv.kubernetes.io/provisioned-by"] = "nasplugin.csi.alibabacloud.com"
	class := sourceNASClass(api)
	class["provisioner"], class["volumeBindingMode"], class["reclaimPolicy"] = "nasplugin.csi.alibabacloud.com", "Immediate", "Retain"
	class["parameters"] = map[string]any{"server": "nas.example.com:/fusion", "volumeAs": "subpath"}
	return a, api, handle, record
}

// 首次独立 NAS 子目录允许 Retain；重复观察必须保留同一消费身份及卷摘要。
func TestNASWorkspaceSourcePublishesFreshRetainedSubpath(t *testing.T) {
	a, api, handle, record := newNASWorkspaceSource(t)
	api.mu.Lock()
	api.objects[a.coreResourcePath("pods", "unrelated")] = map[string]any{"metadata": map[string]any{"name": "unrelated", "uid": "unrelated"}, "spec": map[string]any{"volumes": []any{map[string]any{"persistentVolumeClaim": map[string]any{"claimName": "other"}}}}}
	api.mu.Unlock()
	resource := sourceReadResource(t, a, handle)
	for range 2 {
		if err := a.reconcileWorkspaceSource(t.Context(), handle, resource); err != nil {
			t.Fatal(err)
		}
	}
	result := sourceResult(t, a, api, record.Binding.Nonce)
	digest := sha256.Sum256([]byte("nas-" + record.Binding.PVCUID))
	if result.Status != "ready" || result.Volume == nil || !result.Volume.Valid() || result.Volume.VolumeHandleDigest != hex.EncodeToString(digest[:]) || result.Volume.CSIDriver != "nasplugin.csi.alibabacloud.com" || result.Volume.PVUID != "pv-uid" || result.Volume.StorageClassUID != "class-uid" {
		t.Fatalf("NAS proof: %+v", result)
	}
	if result.Binding.PVCUID != record.Binding.PVCUID || result.Binding.SandboxUID != record.Binding.SandboxUID || result.Binding.SpecDigest != string(handle.SpecDigest) || result.Binding.PodUID != "pod-uid-a" || result.Binding.ConsumerGeneration != 1 {
		t.Fatalf("NAS binding: %+v", result.Binding)
	}
	_, persisted, err := a.readWorkspaceSource(t.Context(), "claim-a")
	if err != nil || persisted.Phase != "consumer_bound" || persisted.Binding != result.Binding {
		t.Fatalf("NAS consumption: %+v %v", persisted, err)
	}
}

func TestNASWorkspaceSourceRejectsUnsafeStorage(t *testing.T) {
	cases := []sourceScenario{
		{"untrusted-driver", func(a *Adapter, _ *workspaceSourceAPI) { a.workspaceSourceCSIDrivers = nil }},
		{"ordinary-csi-retain", func(a *Adapter, api *workspaceSourceAPI) {
			a.workspaceSourceCSIDrivers = []string{"test.csi.example"}
			sourceNASCSI(api)["driver"] = "test.csi.example"
			sourceNASClass(api)["provisioner"] = "test.csi.example"
			sourcePVMetadata(api)["annotations"].(map[string]any)["pv.kubernetes.io/provisioned-by"] = "test.csi.example"
		}},
		{"wrong-fstype", func(_ *Adapter, api *workspaceSourceAPI) { sourceNASCSI(api)["fsType"] = "nfs" }},
		{"missing-fstype", func(_ *Adapter, api *workspaceSourceAPI) { delete(sourceNASCSI(api), "fsType") }},
		{"wrong-handle", func(_ *Adapter, api *workspaceSourceAPI) { sourceNASCSI(api)["volumeHandle"] = "nas-old" }},
		{"wrong-path", func(_ *Adapter, api *workspaceSourceAPI) { sourceNASAttributes(api)["path"] = "/fusion/nas-other" }},
		{"shared-root", func(_ *Adapter, api *workspaceSourceAPI) { sourceNASAttributes(api)["path"] = "/fusion" }},
		{"nested-child", func(_ *Adapter, api *workspaceSourceAPI) {
			sourceNASAttributes(api)["path"] = sourceNASAttributes(api)["path"].(string) + "/child"
		}},
		{"path-traversal", func(_ *Adapter, api *workspaceSourceAPI) {
			sourceNASAttributes(api)["path"] = sourceNASAttributes(api)["path"].(string) + "/../other"
		}},
		{"wrong-server", func(_ *Adapter, api *workspaceSourceAPI) { sourceNASAttributes(api)["server"] = "other.example.com" }},
		{"missing-class-subpath", func(_ *Adapter, api *workspaceSourceAPI) { delete(sourceNASParameters(api), "volumeAs") }},
		{"wrong-class-subpath", func(_ *Adapter, api *workspaceSourceAPI) { sourceNASParameters(api)["volumeAs"] = "filesystem" }},
		{"missing-pv-subpath", func(_ *Adapter, api *workspaceSourceAPI) { delete(sourceNASAttributes(api), "volumeAs") }},
		{"wrong-pv-subpath", func(_ *Adapter, api *workspaceSourceAPI) { sourceNASAttributes(api)["volumeAs"] = "filesystem" }},
		{"missing-class-retain", func(_ *Adapter, api *workspaceSourceAPI) { delete(sourceNASClass(api), "reclaimPolicy") }},
		{"class-delete", func(_ *Adapter, api *workspaceSourceAPI) { sourceNASClass(api)["reclaimPolicy"] = "Delete" }},
		{"wait-for-consumer", func(_ *Adapter, api *workspaceSourceAPI) {
			sourceNASClass(api)["volumeBindingMode"] = "WaitForFirstConsumer"
		}},
		{"pv-rwx", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["accessModes"] = []string{"ReadWriteMany"}
		}},
		{"pv-extra-mode", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["accessModes"] = []string{"ReadWriteOnce", "ReadWriteMany"}
		}},
		{"claim-rwx", func(a *Adapter, api *workspaceSourceAPI) {
			sourceClaimSpec(a, api)["accessModes"] = []string{"ReadWriteMany"}
		}},
		{"pv-block", func(_ *Adapter, api *workspaceSourceAPI) { sourcePVSpec(api)["volumeMode"] = "Block" }},
		{"claim-block", func(a *Adapter, api *workspaceSourceAPI) { sourceClaimSpec(a, api)["volumeMode"] = "Block" }},
		{"old-pv", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVMetadata(api)["creationTimestamp"] = "2020-01-01T00:00:00Z"
		}},
		{"missing-pv-time", func(_ *Adapter, api *workspaceSourceAPI) { delete(sourcePVMetadata(api), "creationTimestamp") }},
		{"missing-claim-time", func(a *Adapter, api *workspaceSourceAPI) {
			delete(api.objects[a.coreResourcePath("persistentvolumeclaims", "claim-a")]["metadata"].(map[string]any), "creationTimestamp")
		}},
		{"wrong-provisioned-by", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVMetadata(api)["annotations"].(map[string]any)["pv.kubernetes.io/provisioned-by"] = "other"
		}},
		{"wrong-claim-uid", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["claimRef"].(map[string]any)["uid"] = "other"
		}},
		{"restore", func(a *Adapter, api *workspaceSourceAPI) {
			sourceClaimSpec(a, api)["dataSource"] = map[string]any{"name": "old"}
		}},
		{"restore-ref", func(a *Adapter, api *workspaceSourceAPI) {
			sourceClaimSpec(a, api)["dataSourceRef"] = map[string]any{"name": "old"}
		}},
		{"selector", func(a *Adapter, api *workspaceSourceAPI) {
			sourceClaimSpec(a, api)["selector"] = map[string]any{"matchLabels": map[string]any{"old": "volume"}}
		}},
		{"mixed-source", func(_ *Adapter, api *workspaceSourceAPI) {
			sourcePVSpec(api)["nfs"] = map[string]any{"server": "nas.example.com", "path": "/fusion"}
		}},
		{"unlabelled-other-consumer", func(a *Adapter, api *workspaceSourceAPI) {
			api.objects[a.coreResourcePath("pods", "other")] = map[string]any{"metadata": map[string]any{"name": "other", "uid": "other"}, "spec": map[string]any{"volumes": []any{map[string]any{"persistentVolumeClaim": map[string]any{"claimName": "claim-a"}}}}}
		}},
	}
	for _, server := range []string{"", ":/fusion", "nas.example.com", "nas.example.com:/", "nas.example.com:relative", "nas.example.com:/fusion/../fusion", "nas.example.com:/fusion/", "nas.example.com:/fusion\\root", "nas.example.com:/fusion\nroot", "nas.example.com:2049:/fusion", "bad host:/fusion", "bad/host:/fusion", "bad\\host:/fusion", "bad,host:/fusion", "bad\thost:/fusion"} {
		cases = append(cases, sourceScenario{"server-" + server, func(_ *Adapter, api *workspaceSourceAPI) { sourceNASParameters(api)["server"] = server }})
	}
	runNASSourceRejections(t, cases)
}

func runNASSourceRejections(t *testing.T, cases []sourceScenario) {
	t.Helper()
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			a, api, handle, record := newNASWorkspaceSource(t)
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
				t.Fatalf("unsafe NAS proof: %+v", result)
			}
		})
	}
}

func TestNASWorkspaceSourceNamespaceReadMustSucceed(t *testing.T) {
	a, api, handle, record := newNASWorkspaceSource(t)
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
	api.mu.Lock()
	defer api.mu.Unlock()
	if api.objects[a.coreResourcePath("configmaps", source.ConfigMapPrefix+record.Binding.Nonce[:40])] != nil {
		t.Fatal("failed namespace observation published source result")
	}
}

func sourcePVMetadata(api *workspaceSourceAPI) map[string]any {
	return api.objects["/api/v1/persistentvolumes/pv-a"]["metadata"].(map[string]any)
}
func sourceNASClass(api *workspaceSourceAPI) map[string]any {
	return api.objects["/apis/storage.k8s.io/v1/storageclasses/class-a"]
}
func sourceNASCSI(api *workspaceSourceAPI) map[string]any {
	return sourcePVSpec(api)["csi"].(map[string]any)
}
func sourceNASAttributes(api *workspaceSourceAPI) map[string]any {
	return sourceNASCSI(api)["volumeAttributes"].(map[string]any)
}
func sourceNASParameters(api *workspaceSourceAPI) map[string]any {
	return sourceNASClass(api)["parameters"].(map[string]any)
}

func TestNASRetainFreshRejectsUnsafeUID(t *testing.T) {
	for _, uid := range []string{"", "a/b", "a\\b", "a:b", "a,b", "a b", "a\nb", "a\tb", "a\x00b"} {
		t.Run(uid, func(t *testing.T) {
			a, _, _, _ := newNASWorkspaceSource(t)
			var claim sourceClaim
			var volume sourcePV
			var class sourceStorageClass
			for endpoint, target := range map[string]any{
				a.coreResourcePath("persistentvolumeclaims", "claim-a"): &claim,
				"/api/v1/persistentvolumes/pv-a":                        &volume,
				"/apis/storage.k8s.io/v1/storageclasses/class-a":        &class,
			} {
				if err := a.get(t.Context(), endpoint, target); err != nil {
					t.Fatal(err)
				}
			}
			claim.Metadata.UID = uid
			volume.Spec.CSI.VolumeHandle = "nas-" + uid
			volume.Spec.CSI.VolumeAttributes["path"] = "/fusion/nas-" + uid
			if sourceNASRetainFresh(claim, volume, class) {
				t.Fatal("unsafe UID granted retained NAS source")
			}
		})
	}
}
