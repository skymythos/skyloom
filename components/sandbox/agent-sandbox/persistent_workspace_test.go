package agentsandbox

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPersistentWorkspaceAllocationReusesIdentityAcrossProviderRestart(t *testing.T) {
	a, api := newWorkspaceSourceAPI(t)
	var creates atomic.Int32
	api.fail = func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/persistentvolumeclaims") {
			creates.Add(1)
		}
		return false
	}
	request := sandbox.PersistentWorkspace{BootstrapOwnerID: "user-a", BootstrapEnvironmentID: "environment-a"}
	first, err := a.EnsurePersistentWorkspace(t.Context(), request)
	if err != nil || !first.Created || first.Reference != "dev-pvc-environment-a" || first.Identity == "" {
		t.Fatalf("initial allocation: %+v %v", first, err)
	}
	restarted, err := New(Config{APIURL: a.apiURL.String(), Namespace: a.namespace, InstallationID: a.installationID, ProviderInstanceID: a.providerInstanceID, DefaultImage: a.defaultImage})
	if err != nil {
		t.Fatal(err)
	}
	second, err := restarted.EnsurePersistentWorkspace(t.Context(), request)
	if err != nil || second.Created || second.Reference != first.Reference || second.Identity != first.Identity || creates.Load() != 1 {
		t.Fatalf("allocation replaced after restart: first=%+v second=%+v creates=%d err=%v", first, second, creates.Load(), err)
	}
}

func TestPersistentWorkspaceMissingIdentityNeverCreatesReplacement(t *testing.T) {
	a, api := newWorkspaceSourceAPI(t)
	workspace := sandbox.PersistentWorkspace{Reference: "claim-a", Identity: "original-volume"}
	if _, err := a.EnsurePersistentWorkspace(t.Context(), workspace); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("missing workspace restore: %v", err)
	}
	if _, err := a.Create(t.Context(), sourceTestSpec(workspace)); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("missing workspace mount: %v", err)
	}
	if count := api.mutationCount(); count != 0 {
		t.Fatalf("missing volume caused %d mutations", count)
	}
}

func TestPersistentWorkspaceStandardVolumeMountPreservesIdentityAndEditTrust(t *testing.T) {
	for _, scenario := range []string{"standard", "replaced", "unmanaged", "deleting", "lost"} {
		t.Run(scenario, func(t *testing.T) {
			a, api := newWorkspaceSourceAPI(t)
			workspace := sandbox.PersistentWorkspace{Reference: "claim-a"}
			status, err := a.EnsurePersistentWorkspace(t.Context(), workspace)
			if err != nil {
				t.Fatal(err)
			}
			workspace.Identity = status.Identity
			claim := api.objects[a.coreResourcePath("persistentvolumeclaims", workspace.Reference)]
			claim["spec"].(map[string]any)["storageClassName"] = "ordinary-csi"
			metadata := claim["metadata"].(map[string]any)
			switch scenario {
			case "replaced":
				metadata["uid"] = "replacement-volume"
			case "unmanaged":
				metadata["labels"] = map[string]any{}
			case "deleting":
				metadata["deletionTimestamp"] = "2026-11-04T00:00:00Z"
			case "lost":
				claim["status"] = map[string]any{"phase": "Lost"}
			}
			before := api.mutationCount()
			handle, err := a.Create(t.Context(), sourceTestSpec(workspace))
			if scenario != "standard" {
				if err == nil || api.mutationCount() != before {
					t.Fatalf("unsafe mount admitted: err=%v mutations=%d", err, api.mutationCount()-before)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertStandardWorkspaceLifecycle(t, a, api, handle, status)
		})
	}
}

func TestStandardNFSRetainCandidateKeepsRuntimeReadyWithoutEditProof(t *testing.T) {
	a, api, handle, record := newBoundWorkspaceSource(t)
	a.workspaceSourceCSIDrivers = []string{"nfs.csi.k8s.io"}
	volume := sourcePVSpec(api)
	volume["persistentVolumeReclaimPolicy"] = "Retain"
	volume["csi"] = map[string]any{"driver": "nfs.csi.k8s.io", "volumeHandle": "nfs.example#fusion/claim-a/pv-a#/export/fusion", "volumeAttributes": map[string]any{"server": "nfs.example", "share": "/export/fusion", "subDir": "fusion/claim-a/pv-a"}}
	class := api.objects["/apis/storage.k8s.io/v1/storageclasses/class-a"]
	class["provisioner"], class["reclaimPolicy"] = "nfs.csi.k8s.io", "Retain"
	class["parameters"] = map[string]any{"server": "nfs.example", "share": "/export/fusion", "subDir": "${pvc.metadata.namespace}/${pvc.metadata.name}/${pv.metadata.name}"}
	api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]["status"] = map[string]any{"podIPs": []any{"10.0.0.4"}, "conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}
	status, err := a.Get(t.Context(), handle)
	if err != nil || !status.Ready || status.Phase != sandbox.PhaseRunning {
		t.Fatalf("native edit proof blocked ordinary runtime: %+v %v", status, err)
	}
	result := sourceResult(t, a, api, record.Binding.Nonce)
	if result.Status != "unavailable" || result.Reason != "source_unsupported" || result.Volume != nil {
		t.Fatalf("standard Retain NFS acquired edit proof: %+v", result)
	}
	workspace, err := a.GetPersistentWorkspace(t.Context(), record.Binding.PVCName)
	if err != nil || workspace.Identity != record.Binding.PVCUID {
		t.Fatalf("native edit rejection changed storage identity: %+v %v", workspace, err)
	}
}

func TestReadySandboxGetSkipsRepeatedWorkspaceSourceReconciliationUntilRuntimeChanges(t *testing.T) {
	a, api, handle, _ := newBoundWorkspaceSource(t)
	sbPath := a.sandboxResourcePath(handle.Properties["sandbox"])
	api.objects[sbPath]["status"] = map[string]any{
		"podIPs":     []any{"10.0.0.4"},
		"conditions": []any{map[string]any{"type": "Ready", "status": "True"}},
	}
	if status, err := a.Get(t.Context(), handle); err != nil || !status.Ready {
		t.Fatalf("initial Get: %+v %v", status, err)
	}

	var sourceTraffic atomic.Int32
	api.fail = func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.Path, "/persistentvolumeclaims") ||
			strings.Contains(r.URL.Path, "/persistentvolumes") ||
			strings.Contains(r.URL.Path, "/pods") ||
			strings.Contains(r.URL.Path, "/configmaps") {
			sourceTraffic.Add(1)
		}
		return false
	}

	for range 5 {
		if status, err := a.Get(t.Context(), handle); err != nil || !status.Ready {
			t.Fatalf("repeated Get: %+v %v", status, err)
		}
	}
	if got := sourceTraffic.Load(); got != 0 {
		t.Fatalf("expected 0 redundant workspace-source Kubernetes requests on ready sandbox, got %d", got)
	}

	api.objects[sbPath]["status"] = map[string]any{
		"podIPs":     []any{"10.0.0.9"},
		"conditions": []any{map[string]any{"type": "Ready", "status": "True"}},
	}
	if status, err := a.Get(t.Context(), handle); err != nil || !status.Ready || status.PodIP != "10.0.0.9" {
		t.Fatalf("Get after PodIP change: %+v %v", status, err)
	}
	if sourceTraffic.Load() == 0 {
		t.Fatal("expected workspace-source reconciliation to re-run when PodIP changes")
	}
}

func assertStandardWorkspaceLifecycle(t *testing.T, a *Adapter, api *workspaceSourceAPI, handle sandbox.Handle, original sandbox.PersistentWorkspaceStatus) {
	t.Helper()
	resource := sourceReadResource(t, a, handle)
	for _, init := range resource.Spec.PodTemplate.Spec.InitContainers {
		if init["name"] == source.InitContainerName {
			t.Fatal("standard volume mount granted native edit proof")
		}
	}
	ctx := operationContext(t, 1)
	if err := a.FenceLifecycleOperation(ctx, handle, original.Reference, original.Identity); err != nil {
		t.Fatal(err)
	}
	if err := a.Stop(ctx, handle); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx, handle); err != nil {
		t.Fatal(err)
	}
	resource = sourceReadResource(t, a, handle)
	for _, volume := range resource.Spec.PodTemplate.Spec.Volumes {
		if volume["name"] != "workspace" && volume["name"] != "home" {
			continue
		}
		if volume["persistentVolumeClaim"].(map[string]any)["claimName"] != original.Reference {
			t.Fatalf("new runtime template changed volume: %+v", volume)
		}
	}
	if err := a.Delete(ctx, handle); err != nil {
		t.Fatal(err)
	}
	observed, err := a.GetPersistentWorkspace(t.Context(), original.Reference)
	if err != nil || observed.Identity != original.Identity {
		t.Fatalf("runtime stop/delete lost original volume: %+v %v", observed, err)
	}
}
