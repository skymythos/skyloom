package agentsandbox

import (
	"context"
	"encoding/json"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestGroupWorkspaceSourceAdmissionUsesGroupOwner(t *testing.T) {
	adapter, api := newWorkspaceSourceAPI(t)
	ctx := sandbox.WithLifecycleOperation(t.Context(), 1, func(context.Context) error { return nil })
	workspace := sourceWorkspaceInput()
	workspace.BootstrapOwnerID = "group-a"
	status, err := adapter.EnsurePersistentWorkspace(ctx, workspace)
	if err != nil || status.Bootstrap == nil {
		t.Fatalf("group allocation: %+v %v", status, err)
	}
	workspace.Identity, workspace.BootstrapNonce = status.Identity, status.Bootstrap.Nonce
	spec := sourceTestSpec(workspace)
	spec.Purpose, spec.OwnerID = sandbox.PurposeGroup, "group-a"
	spec.Bootstrap.Runtime.Env = []sandbox.EnvVar{{Name: "FUSION_GROUP_SANDBOX_ID", Value: "group-a"}, {Name: "FUSION_GROUP_SANDBOX_ENVIRONMENT_ID", Value: workspace.BootstrapEnvironmentID}}
	handle, err := adapter.Create(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = adapter.Create(ctx, spec); err != nil {
		t.Fatal("group idempotent create:", err)
	}
	api.mu.Lock()
	raw, err := json.Marshal(api.objects[adapter.coreResourcePath("persistentvolumeclaims", workspace.Reference)])
	api.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var claim sourceClaim
	if err = json.Unmarshal(raw, &claim); err != nil {
		t.Fatal(err)
	}
	record, err := decodeSourceRecord(claim.Metadata.objectMetadata)
	if err != nil {
		t.Fatal(err)
	}
	if record.Binding.OwnerID != "group-a" || record.Binding.EnvironmentID != workspace.BootstrapEnvironmentID {
		t.Fatalf("group bootstrap ownership: %+v", record.Binding)
	}
	if handle.TaskID != spec.TaskID {
		t.Fatal(handle)
	}
}
