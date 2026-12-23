package agentsandbox

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkspaceSourceLostCreateResponseRecoversOriginalNonce(t *testing.T) {
	a, api := newWorkspaceSourceAPI(t)
	var calls atomic.Int32
	api.fail = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/persistentvolumeclaims") || calls.Add(1) != 1 {
			return false
		}
		api.serve(httptest.NewRecorder(), r)
		http.Error(w, "lost create response", http.StatusInternalServerError)
		return true
	}
	status, err := a.EnsurePersistentWorkspace(t.Context(), sourceWorkspaceInput())
	if err != nil || status.Created || status.Bootstrap == nil {
		t.Fatalf("response loss: %+v %v", status, err)
	}
	retry, err := a.EnsurePersistentWorkspace(t.Context(), sourceWorkspaceInput())
	if err != nil || *retry.Bootstrap != *status.Bootstrap {
		t.Fatal("recovery changed nonce", err)
	}
}

func TestWorkspaceSourceConcurrentLegacyCreateDoesNotGainCandidate(t *testing.T) {
	a, api := newWorkspaceSourceAPI(t)
	api.fail = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/persistentvolumeclaims") {
			return false
		}
		api.serve(httptest.NewRecorder(), r)
		api.mu.Lock()
		delete(api.objects[a.coreResourcePath("persistentvolumeclaims", "claim-a")]["metadata"].(map[string]any), "annotations")
		api.mu.Unlock()
		http.Error(w, "concurrent legacy PVC", http.StatusConflict)
		return true
	}
	status, err := a.EnsurePersistentWorkspace(t.Context(), sourceWorkspaceInput())
	if err != nil || status.Bootstrap != nil {
		t.Fatalf("legacy conflict adopted: %+v %v", status, err)
	}
}

func TestWorkspaceSourceUnknownCASResponseReadsCommittedIdentity(t *testing.T) {
	a, api, handle, record := newBoundWorkspaceSource(t)
	var calls atomic.Int32
	api.fail = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPatch || !strings.HasSuffix(r.URL.Path, "/claim-a") || calls.Add(1) != 1 {
			return false
		}
		api.serve(httptest.NewRecorder(), r)
		http.Error(w, "lost CAS response", http.StatusInternalServerError)
		return true
	}
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err != nil {
		t.Fatal(err)
	}
	if result := sourceResult(t, a, api, record.Binding.Nonce); result.Binding.PodUID != "pod-uid-a" || result.Status != "ready" {
		t.Fatal(result)
	}
}

func TestWorkspaceSourceUnsupportedWriterReservesBeforePodCreation(t *testing.T) {
	a, api := newWorkspaceSourceAPI(t)
	workspace := sourceWorkspaceInput()
	status, err := a.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	workspace.BootstrapNonce = status.Bootstrap.Nonce
	unsupported := sourceTestSpec(workspace)
	unsupported.Bootstrap.Runtime.Image = "registry.example/old@sha256:" + strings.Repeat("b", 64)
	entered, proceed := make(chan struct{}), make(chan struct{})
	original := api.before
	api.before = func(method, path string, body map[string]any) {
		original(method, path, body)
		if method == http.MethodPost && strings.HasSuffix(path, "/sandboxes") {
			close(entered)
			<-proceed
		}
	}
	finished := make(chan error, 1)
	go func() { _, err := a.Create(t.Context(), unsupported); finished <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("unsupported creation never reserved")
	}
	competing := sourceTestSpec(workspace)
	competing.SandboxID = "dev-other"
	if _, err := a.Create(t.Context(), competing); err == nil {
		t.Error("eligible writer stole unsupported reservation")
	}
	close(proceed)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	_, record, err := a.readWorkspaceSource(t.Context(), workspace.Reference)
	if err != nil || record.Phase != "sandbox_bound" || record.Binding.RunnerImage != unsupported.Bootstrap.Runtime.Image {
		t.Fatal(record, err)
	}
}

func TestWorkspaceSourceRejectsLegacyMountBypass(t *testing.T) {
	a, _, handle, _ := newBoundWorkspaceSource(t)
	spec := sourceTestSpec(sourceWorkspaceInput())
	spec.SandboxID = "dev-bypass"
	if _, err := a.Create(t.Context(), spec); err == nil {
		t.Fatal("source claim admitted without nonce")
	}
	spec.PersistentWorkspace = nil
	if _, err := a.Create(t.Context(), spec); err != nil {
		t.Fatal("ordinary nonpersistent Agent rejected", err)
	}
	if _, err := a.Get(t.Context(), handle); err != nil {
		t.Fatal(err)
	}
}
