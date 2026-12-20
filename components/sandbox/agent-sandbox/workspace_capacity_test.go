package agentsandbox

import "testing"

func TestWorkspaceCapacityOnlyControlsNewVolumeAllocation(t *testing.T) {
	adapter, api := newWorkspaceSourceAPI(t)
	workspace := sourceWorkspaceInput()
	workspace.SizeGiB = 180
	allocated, err := adapter.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil || allocated.SizeGiB != 180 {
		t.Fatalf("requested capacity not allocated: %+v, %v", allocated, err)
	}
	mutations := api.mutationCount()
	workspace.SizeGiB = 240
	workspace.Identity = allocated.Identity
	retained, err := adapter.EnsurePersistentWorkspace(t.Context(), workspace)
	if err != nil || retained.Identity != allocated.Identity || retained.SizeGiB != 180 || api.mutationCount() != mutations {
		t.Fatalf("catalog edit resized or replaced existing volume: %+v, %v", retained, err)
	}
}

func TestWorkspaceRejectsInvalidCapacityBeforeAllocation(t *testing.T) {
	adapter, api := newWorkspaceSourceAPI(t)
	for _, capacity := range []int{-1, 65537} {
		workspace := sourceWorkspaceInput()
		workspace.SizeGiB = capacity
		if _, err := adapter.EnsurePersistentWorkspace(t.Context(), workspace); err == nil {
			t.Fatalf("invalid capacity accepted: %d", capacity)
		}
	}
	if api.mutationCount() != 0 {
		t.Fatal("invalid capacity created storage")
	}
}
