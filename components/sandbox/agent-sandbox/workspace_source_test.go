package agentsandbox

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func TestWorkspaceSourceFirstConsumerThroughGet(t *testing.T) {
	adapter, api, handle, record := newBoundWorkspaceSource(t)
	status, err := adapter.Get(t.Context(), handle)
	if err != nil || status.Ready {
		t.Fatalf("pending Get: %+v %v", status, err)
	}
	result := sourceResult(t, adapter, api, record.Binding.Nonce)
	if result.Status != "ready" || result.Binding.ConsumerGeneration != 1 || result.Binding.PodUID != "pod-uid-a" || result.Volume == nil || result.Volume.CSIDriver != "test.csi.example" {
		t.Fatalf("proof: %+v", result)
	}
	resource := sourceReadResource(t, adapter, handle)
	if err := adapter.reconcileWorkspaceSource(t.Context(), handle, resource); err != nil {
		t.Fatal(err)
	}
	if sourceResult(t, adapter, api, record.Binding.Nonce).Binding != result.Binding {
		t.Fatal("idempotent observation changed binding")
	}
}

func TestWorkspaceSourceCandidateRetryAndLegacy(t *testing.T) {
	adapter, api := newWorkspaceSourceAPI(t)
	workspace := sourceWorkspaceInput()
	first, err := adapter.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil || first.Bootstrap == nil {
		t.Fatalf("candidate: %+v %v", first, err)
	}
	second, err := adapter.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil || *first.Bootstrap != *second.Bootstrap {
		t.Fatal("candidate retry changed source")
	}
	workspace.BootstrapOwnerID = "other-owner"
	if _, err := adapter.EnsurePersistentWorkspace(t.Context(), workspace); err == nil {
		t.Fatal("foreign owner accepted")
	}
	api.mu.Lock()
	claim := api.objects[adapter.coreResourcePath("persistentvolumeclaims", "claim-a")]
	delete(claim["metadata"].(map[string]any), "annotations")
	before := api.mutations
	api.mu.Unlock()
	workspace.BootstrapOwnerID = "user-a"
	legacy, err := adapter.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil || legacy.Bootstrap != nil {
		t.Fatal("legacy PVC gained source")
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if api.mutations != before {
		t.Fatal("legacy PVC mutated")
	}
}

func TestWorkspaceSourceConcurrentConsumerCAS(t *testing.T) {
	adapter, api, handle, record := newBoundWorkspaceSource(t)
	resource := sourceReadResource(t, adapter, handle)
	var group sync.WaitGroup
	failures := make(chan error, 2)
	for range 2 {
		group.Go(func() { failures <- adapter.reconcileWorkspaceSource(context.Background(), handle, resource) })
	}
	group.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	if result := sourceResult(t, adapter, api, record.Binding.Nonce); result.Binding.PodUID != "pod-uid-a" {
		t.Fatal(result)
	}
	api.mu.Lock()
	api.objects[adapter.coreResourcePath("pods", "pod-a")]["metadata"].(map[string]any)["uid"] = "replacement-pod"
	api.mu.Unlock()
	if err := adapter.reconcileWorkspaceSource(t.Context(), handle, resource); err == nil {
		t.Fatal("replacement Pod reused proof")
	}
	if sourceResult(t, adapter, api, record.Binding.Nonce).Binding.PodUID != "pod-uid-a" {
		t.Fatal("original binding overwritten")
	}
}

func TestWorkspaceSourceRejectsConfigMapMismatchAndReadFailure(t *testing.T) {
	adapter, api, handle, record := newBoundWorkspaceSource(t)
	resource := sourceReadResource(t, adapter, handle)
	if err := adapter.reconcileWorkspaceSource(t.Context(), handle, resource); err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	object := api.objects[adapter.coreResourcePath("configmaps", source.ConfigMapPrefix+record.Binding.Nonce[:40])]
	object["data"].(map[string]any)[source.ProviderDataKey] = `{}`
	api.mu.Unlock()
	if err := adapter.reconcileWorkspaceSource(t.Context(), handle, resource); err == nil {
		t.Fatal("immutable mismatch replaced")
	}
	api.fail = func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/api/v1/persistentvolumes/") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return true
		}
		return false
	}
	if err := adapter.reconcileWorkspaceSource(t.Context(), handle, resource); err == nil {
		t.Fatal("volume read failure ignored")
	}
	if _, err := adapter.Get(t.Context(), handle); err != nil {
		t.Fatalf("source failure broke Agent observation: %v", err)
	}
}

func TestWorkspaceSourceCASConflictRetriesWithoutReset(t *testing.T) {
	adapter, api, handle, record := newBoundWorkspaceSource(t)
	var conflicts atomic.Int32
	api.fail = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/claim-a") && conflicts.Add(1) == 1 {
			http.Error(w, "conflict", http.StatusConflict)
			return true
		}
		return false
	}
	if err := adapter.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, adapter, handle)); err != nil {
		t.Fatal(err)
	}
	if conflicts.Load() < 2 || sourceResult(t, adapter, api, record.Binding.Nonce).Status != "ready" {
		t.Fatal("CAS retry did not preserve candidate")
	}
}

func TestWorkspaceSourceCreateRejectsForgedCandidate(t *testing.T) {
	adapter, api := newWorkspaceSourceAPI(t)
	workspace := sourceWorkspaceInput()
	status, err := adapter.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	workspace.BootstrapNonce = strings.Repeat("b", 64)
	if _, err := adapter.Create(t.Context(), sourceTestSpec(workspace)); err == nil {
		t.Fatal("forged nonce accepted")
	}
	workspace.BootstrapNonce = status.Bootstrap.Nonce
	handle, err := adapter.Create(t.Context(), sourceTestSpec(workspace))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Create(t.Context(), sourceTestSpec(workspace)); err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	claim := api.objects[adapter.coreResourcePath("persistentvolumeclaims", workspace.Reference)]
	claim["spec"].(map[string]any)["dataSource"] = map[string]any{"kind": "VolumeSnapshot", "name": "old"}
	api.mu.Unlock()
	if _, err := adapter.Create(t.Context(), sourceTestSpec(workspace)); err == nil {
		t.Fatal("restored claim accepted")
	}
	if handle.ProviderID != "agent-sandbox" {
		t.Fatal(handle)
	}
}

func TestWorkspaceSourceUnknownImageKeepsAgentTemplate(t *testing.T) {
	a, api := newWorkspaceSourceAPI(t)
	a.workspaceSourceRunnerImages = nil
	workspace := sourceWorkspaceInput()
	status, err := a.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	workspace.BootstrapNonce = status.Bootstrap.Nonce
	handle, err := a.Create(t.Context(), sourceTestSpec(workspace))
	if err != nil {
		t.Fatal(err)
	}
	resource := sourceReadResource(t, a, handle)
	if sourceClaimName(resource) != "" || len(resource.Spec.PodTemplate.Spec.InitContainers) != 1 {
		t.Fatal("unsupported image injected source wait")
	}
	claim, record, err := a.readWorkspaceSource(t.Context(), workspace.Reference)
	if err != nil || record.Phase != "sandbox_bound" || claim.Metadata.UID == "" {
		t.Fatal(record, err)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.objects) == 0 {
		t.Fatal("Agent resources not created")
	}
}
