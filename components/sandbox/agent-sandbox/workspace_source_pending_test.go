package agentsandbox

import (
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func TestWorkspaceSourceWaitsForPodSchedulingAndInitObservation(t *testing.T) {
	a, api, handle, record := newBoundWorkspaceSource(t)
	resource := sourceReadResource(t, a, handle)
	podPath := a.coreResourcePath("pods", "pod-a")
	resultPath := a.coreResourcePath("configmaps", source.ConfigMapPrefix+record.Binding.Nonce[:40])
	api.mu.Lock()
	pod := api.objects[podPath]
	savedStatus := pod["status"]
	delete(pod["spec"].(map[string]any), "nodeName")
	delete(pod, "status")
	api.mu.Unlock()
	for _, scheduled := range []bool{false, true} {
		api.mu.Lock()
		if scheduled {
			pod["spec"].(map[string]any)["nodeName"] = "node-a"
		}
		api.mu.Unlock()
		if err := a.reconcileWorkspaceSource(t.Context(), handle, resource); err != nil {
			t.Fatal(err)
		}
		api.mu.Lock()
		published := api.objects[resultPath] != nil
		api.mu.Unlock()
		if published {
			t.Fatalf("pending observation was permanently published: scheduled=%v", scheduled)
		}
	}
	api.mu.Lock()
	pod["status"] = savedStatus
	api.mu.Unlock()
	if err := a.reconcileWorkspaceSource(t.Context(), handle, resource); err != nil {
		t.Fatal(err)
	}
	if result := sourceResult(t, a, api, record.Binding.Nonce); result.Status != "ready" {
		t.Fatalf("observed safe first init cannot recover: %+v", result)
	}
}
