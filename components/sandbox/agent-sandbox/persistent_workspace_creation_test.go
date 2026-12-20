package agentsandbox

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func TestWorkspaceCreatedOwnershipRequiresOriginalCandidateAfterPost(t *testing.T) {
	for _, candidate := range []string{"missing", "different"} {
		t.Run(candidate, func(t *testing.T) {
			a, api := newWorkspaceSourceAPI(t)
			api.fail = func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/persistentvolumeclaims") {
					return false
				}
				api.serve(httptest.NewRecorder(), r)
				api.mu.Lock()
				metadata := api.objects[a.coreResourcePath("persistentvolumeclaims", "claim-a")]["metadata"].(map[string]any)
				metadata["uid"] = "replacement-volume"
				if candidate == "missing" {
					delete(metadata, "annotations")
				} else {
					annotations := metadata["annotations"].(map[string]any)
					var record source.Record
					if err := json.Unmarshal([]byte(annotations[source.AnnotationKey].(string)), &record); err != nil {
						t.Error(err)
					}
					record.Binding.Nonce = strings.Repeat("b", 64)
					value, err := json.Marshal(record)
					if err != nil {
						t.Error(err)
					}
					annotations[source.AnnotationKey] = string(value)
				}
				api.mu.Unlock()
				w.WriteHeader(http.StatusCreated)
				return true
			}
			status, err := a.EnsurePersistentWorkspace(t.Context(), sourceWorkspaceInput())
			if err != nil || status.Created || status.Identity != "replacement-volume" {
				t.Fatalf("replacement volume gained creation ownership: %+v %v", status, err)
			}
		})
	}
}

func TestLegacyWorkspaceCreateRetryRetainsVolumeWhenIdentityChangesDigest(t *testing.T) {
	a, api := newWorkspaceSourceAPI(t)
	workspace := sourceWorkspaceInput()
	allocated, err := a.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil || allocated.Bootstrap == nil {
		t.Fatalf("allocate legacy workspace: %+v %v", allocated, err)
	}
	workspace.BootstrapNonce = allocated.Bootstrap.Nonce
	legacy, err := a.Create(t.Context(), sourceTestSpec(workspace))
	if err != nil {
		t.Fatal(err)
	}
	before := api.mutationCount()
	workspace.Identity = allocated.Identity
	if _, err := a.Create(t.Context(), sourceTestSpec(workspace)); err == nil {
		t.Fatal("legacy runtime accepted a different complete spec digest")
	}
	retained, err := a.GetPersistentWorkspace(t.Context(), allocated.Reference)
	if err != nil || retained.Identity != allocated.Identity {
		t.Fatalf("failed legacy retry changed volume: before=%+v after=%+v err=%v", allocated, retained, err)
	}
	observed, err := a.Get(t.Context(), legacy)
	if err != nil || observed.Phase == "" {
		t.Fatalf("failed legacy retry lost runtime: %+v %v", observed, err)
	}
	if api.mutationCount() != before {
		t.Fatalf("retry mutated existing runtime or storage: before=%d after=%d", before, api.mutationCount())
	}
}
