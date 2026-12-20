package agentsandbox

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func newHibernationFixture(t *testing.T, supportsCR bool, expected *sandbox.CheckpointMetadata) (*Adapter, *fencingAPI, sandbox.Handle) {
	t.Helper()
	a, api, handle, _ := resourceResizeFixture(t)
	a.supportsMemoryCheckpoint = supportsCR
	if expected != nil {
		copyMeta := *expected
		a.checkpointExpectedMetadata = &copyMeta
	}
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	object["spec"].(map[string]any)["operatingMode"] = "Running"
	return a, api, handle
}

func TestHibernationDisabledFallsBackToStopAndStart(t *testing.T) {
	a, api, handle := newHibernationFixture(t, false, nil)
	if cap := a.HibernationCapability(t.Context(), handle); cap.SupportsMemoryCheckpoint {
		t.Fatal("expected SupportsMemoryCheckpoint to default to false")
	}
	ctx := operationContext(t, 1)
	if err := a.FenceLifecycleOperation(ctx, handle, "dev-owner", "uid-4"); err != nil {
		t.Fatal(err)
	}
	if err := a.Hibernate(ctx, handle); err != nil {
		t.Fatalf("Hibernate() fallback error = %v", err)
	}
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	if object["spec"].(map[string]any)["operatingMode"] != "Suspended" {
		t.Fatalf("operatingMode = %v, want Suspended", object["spec"].(map[string]any)["operatingMode"])
	}
	annotations := object["metadata"].(map[string]any)["annotations"].(map[string]any)
	if annotations[checkpointFenceKey] != nil {
		t.Fatalf("disabled hibernation should not write checkpoint fence: %v", annotations)
	}
	if err := a.Wake(ctx, handle); err != nil {
		t.Fatalf("Wake() fallback error = %v", err)
	}
	if object["spec"].(map[string]any)["operatingMode"] != "Running" {
		t.Fatalf("operatingMode = %v, want Running", object["spec"].(map[string]any)["operatingMode"])
	}
}

func TestHibernateAndWakeWithCheckpointFence(t *testing.T) {
	expected := sandbox.CheckpointMetadata{
		RunscVersion:      "20260101.0",
		NodeArch:          "amd64",
		CPUFeaturesHash:   "avx2",
		RunnerImageDigest: runtimeTestImage("a"),
		CPULimitMillis:    2000,
		MemoryLimitMiB:    4096,
	}
	a, api, handle := newHibernationFixture(t, true, &expected)
	if cap := a.HibernationCapability(t.Context(), handle); !cap.SupportsMemoryCheckpoint {
		t.Fatal("expected SupportsMemoryCheckpoint to be true")
	}
	ctx := operationContext(t, 1)
	if err := a.FenceLifecycleOperation(ctx, handle, "dev-owner", "uid-4"); err != nil {
		t.Fatal(err)
	}
	if err := a.Hibernate(ctx, handle); err != nil {
		t.Fatalf("Hibernate() error = %v", err)
	}
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
	annotations := object["metadata"].(map[string]any)["annotations"].(map[string]any)
	if annotations[checkpointFenceKey] == "" || annotations[checkpointMetadataKey] == "" {
		t.Fatalf("missing checkpoint annotations after Hibernate: %#v", annotations)
	}

	if err := a.Wake(ctx, handle); err != nil {
		t.Fatalf("Wake() error = %v", err)
	}
	if object["spec"].(map[string]any)["operatingMode"] != "Running" {
		t.Fatalf("operatingMode = %v, want Running", object["spec"].(map[string]any)["operatingMode"])
	}
}

func TestWakeRejectsIncompatibleCheckpointFences(t *testing.T) {
	expected := sandbox.CheckpointMetadata{
		RunscVersion:    "20260101.0",
		NodeArch:        "amd64",
		CPUFeaturesHash: "avx2",
	}

	for _, tc := range []struct {
		name   string
		mutate func(a *Adapter, object map[string]any)
	}{
		{"missing fence", func(_ *Adapter, object map[string]any) {
			annotations := object["metadata"].(map[string]any)["annotations"].(map[string]any)
			delete(annotations, checkpointFenceKey)
		}},
		{"invalid metadata json", func(_ *Adapter, object map[string]any) {
			annotations := object["metadata"].(map[string]any)["annotations"].(map[string]any)
			annotations[checkpointMetadataKey] = "{not-json"
		}},
		{"tampered fence digest", func(_ *Adapter, object map[string]any) {
			annotations := object["metadata"].(map[string]any)["annotations"].(map[string]any)
			annotations[checkpointFenceKey] = "sha256:tampered"
		}},
		{"runsc version drift", func(a *Adapter, _ map[string]any) {
			a.checkpointExpectedMetadata.RunscVersion = "20260201.0"
		}},
		{"node arch drift", func(a *Adapter, _ map[string]any) {
			a.checkpointExpectedMetadata.NodeArch = "arm64"
		}},
		{"runner image drift", func(_ *Adapter, object map[string]any) {
			runner := object["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
			runner["image"] = runtimeTestImage("b")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, api, handle := newHibernationFixture(t, true, &expected)
			ctx := operationContext(t, 1)
			if err := a.FenceLifecycleOperation(ctx, handle, "dev-owner", "uid-4"); err != nil {
				t.Fatal(err)
			}
			if err := a.Hibernate(ctx, handle); err != nil {
				t.Fatal(err)
			}
			object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
			tc.mutate(a, object)
			err := a.Wake(ctx, handle)
			if !errors.Is(err, sandbox.ErrCheckpointIncompatible) {
				t.Fatalf("Wake() error = %v, want ErrCheckpointIncompatible", err)
			}
		})
	}
}

func TestUpgradeAndResizeClearStaleCheckpointFencesAndRetainPVC(t *testing.T) {
	expected := sandbox.CheckpointMetadata{
		RunscVersion:    "20260101.0",
		NodeArch:        "amd64",
		CPUFeaturesHash: "avx2",
	}
	t.Run("runtime upgrade clears checkpoint fence", func(t *testing.T) {
		a, api, handle := newHibernationFixture(t, true, &expected)
		ctx := operationContext(t, 1)
		if err := a.FenceLifecycleOperation(ctx, handle, "dev-owner", "uid-4"); err != nil {
			t.Fatal(err)
		}
		if err := a.Hibernate(ctx, handle); err != nil {
			t.Fatal(err)
		}
		from, err := a.InspectDevelopmentRuntime(ctx, handle)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.UpgradeDevelopmentRuntime(ctx, handle, from, runtimeTestImage("b")); err != nil {
			t.Fatalf("UpgradeDevelopmentRuntime() error = %v", err)
		}
		object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
		annotations := object["metadata"].(map[string]any)["annotations"].(map[string]any)
		if annotations[checkpointFenceKey] != nil || annotations[checkpointMetadataKey] != nil {
			t.Fatalf("stale checkpoint annotations were not cleared: %#v", annotations)
		}
		if api.objects[a.coreResourcePath("persistentvolumeclaims", "dev-owner")] == nil {
			t.Fatal("PVC was deleted during upgrade")
		}
		if err := a.Wake(ctx, handle); !errors.Is(err, sandbox.ErrCheckpointIncompatible) {
			t.Fatalf("Wake() after runtime upgrade = %v, want ErrCheckpointIncompatible", err)
		}
		if err := a.Start(ctx, handle); err != nil {
			t.Fatalf("cold Start() fallback after upgrade error = %v", err)
		}
	})

	t.Run("resource resize clears checkpoint fence", func(t *testing.T) {
		a, api, handle := newHibernationFixture(t, true, &expected)
		ctx := operationContext(t, 1)
		if err := a.FenceLifecycleOperation(ctx, handle, "dev-owner", "uid-4"); err != nil {
			t.Fatal(err)
		}
		if err := a.Hibernate(ctx, handle); err != nil {
			t.Fatal(err)
		}
		from, err := a.InspectDevelopmentResources(ctx, handle)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.ResizeDevelopmentResources(ctx, handle, from, increasedDevelopmentResources()); err != nil {
			t.Fatalf("ResizeDevelopmentResources() error = %v", err)
		}
		object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]
		annotations := object["metadata"].(map[string]any)["annotations"].(map[string]any)
		if annotations[checkpointFenceKey] != nil || annotations[checkpointMetadataKey] != nil {
			t.Fatalf("stale checkpoint annotations were not cleared on resize: %#v", annotations)
		}
		if err := a.Wake(ctx, handle); !errors.Is(err, sandbox.ErrCheckpointIncompatible) {
			t.Fatalf("Wake() after resize = %v, want ErrCheckpointIncompatible", err)
		}
	})
}

func TestGetPopulatesObservedNodeName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"spec":{"operatingMode":"Running"},"status":{"podIPs":["10.244.2.37"],"nodeName":"worker-node-3","conditions":[{"type":"Ready","status":"True"}]}}`))
	}))
	t.Cleanup(server.Close)
	a := newAdapter(t, server.URL)
	a.apiURL, _ = url.Parse(server.URL)
	status, err := a.Get(t.Context(), testHandle())
	if err != nil {
		t.Fatal(err)
	}
	if status.NodeName != "worker-node-3" || status.PodIP != "10.244.2.37" {
		t.Fatalf("status = %#v", status)
	}
}

func TestCheckpointFenceValidationErrors(t *testing.T) {
	a, _, handle := newHibernationFixture(t, true, nil)
	badHandle := handle
	badHandle.ProviderID = "other"
	if err := a.Hibernate(t.Context(), badHandle); err == nil {
		t.Fatal("expected invalid handle error on Hibernate")
	}
	if err := a.Wake(t.Context(), badHandle); err == nil {
		t.Fatal("expected invalid handle error on Wake")
	}
	raw, _ := json.Marshal(sandbox.CheckpointMetadata{})
	if len(raw) == 0 || !strings.Contains(string(raw), "runscVersion") {
		t.Fatalf("unexpected marshaled checkpoint metadata: %s", raw)
	}

	configured, err := New(Config{
		APIURL:                     "http://127.0.0.1:1",
		Namespace:                  "fusion",
		InstallationID:             "fusion-local",
		DefaultImage:               runtimeTestImage("a"),
		SupportsMemoryCheckpoint:   true,
		CheckpointExpectedMetadata: &sandbox.CheckpointMetadata{RunscVersion: "v1", NodeArch: "amd64", CPUFeaturesHash: "avx2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !configured.HibernationCapability(t.Context(), handle).SupportsMemoryCheckpoint || configured.checkpointExpectedMetadata == nil {
		t.Fatalf("configured hibernation options lost: %+v", configured)
	}
}
