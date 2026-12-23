package application

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestRetiredManagedExecutionRejectsBeforeCredentialAndToolPreparation(t *testing.T) {
	t.Parallel()
	target := collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetMachine, MachineID: integrationMachine}
	preparer := managedRoleRuntimePreparer{}
	if _, err := preparer.Prepare(t.Context(), iam.Principal{}, managedruntime.StartRequest{Target: &target}); !errors.Is(err, managedruntime.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := preparer.Prepare(t.Context(), iam.Principal{}, managedruntime.StartRequest{ExecutionBinding: &collaboration.ExecutionBinding{LocalCLI: &executionmanifest.LocalCLISelection{}}}); !errors.Is(err, managedruntime.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestCloudCapabilitiesRejectRetiredSelectionAndMissingRegistry(t *testing.T) {
	t.Parallel()
	bridge := cloudCapabilityBridge{}
	if _, close, err := bridge.Open(t.Context(), iam.Principal{}, "conversation", "turn", integrationWorkspace, nil); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || close != nil {
		t.Fatalf("err=%v", err)
	}
	ctx := executionenvironment.WithMachine(t.Context(), integrationMachine)
	if _, close, err := bridge.Open(ctx, iam.Principal{}, "conversation", "turn", integrationWorkspace, nil); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || close != nil {
		t.Fatalf("err=%v", err)
	}
}
