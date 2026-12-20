package workflow

import (
	"errors"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestDependencyValidatorChecksRuntimeAndTaskDefaultModel(t *testing.T) {
	validator := NewDependencyValidator(nil, stageregistry.NewMemory(), nil)
	valid := stageregistry.Spec{AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}, Model: "task-default"}
	if err := validator.ValidateWorkNodeModelCompatibility(t.Context(), valid); err != nil {
		t.Fatalf("task-default compatibility: %v", err)
	}
	invalid := valid
	invalid.AgentRuntime.Name = "unknown-runtime"
	if err := validator.ValidateWorkNodeModelCompatibility(t.Context(), invalid); !errors.Is(err, stageregistry.ErrInvalid) {
		t.Fatalf("invalid runtime error = %v", err)
	}
}

func TestDependencyValidatorReportsMissingFlowRelease(t *testing.T) {
	validator := NewDependencyValidator(nil, stageregistry.NewMemory(), nil)
	missing, err := validator.MissingFlowDependencies(t.Context(), "workspace-a", flowregistry.Spec{WorkNodes: []flowspec.WorkNode{{Template: &flowspec.WorkNodeReference{Name: "review", Version: "latest"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != "WorkNode review@latest" {
		t.Fatalf("missing = %#v", missing)
	}
}

func TestDependencyValidatorFailsClosedWithoutStageRegistry(t *testing.T) {
	validator := NewDependencyValidator(nil, nil, nil)
	if _, err := validator.MissingFlowDependencies(t.Context(), "workspace-a", flowregistry.Spec{}); err == nil {
		t.Fatal("missing worknode registry must fail closed")
	}
}

func TestPublishedStageDependenciesAreCheckedWithoutSuggestedVersion(t *testing.T) {
	worknodes := stageregistry.NewMemory()
	if _, err := worknodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "manual-review", Spec: stageregistry.Spec{Title: "Review", Model: "task-default", Skills: []string{"missing-skill@latest"}, UnitGate: "test", Timeout: "PT30M", Prompt: "Review"}}); err != nil {
		t.Fatal(err)
	}
	validator := NewDependencyValidator(nil, worknodes, nil)
	missing, err := validator.MissingPublishedWorkNodeDependencies(t.Context(), iam.Principal{SubjectID: "user-1"}, "workspace-a", "manual-review")
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != "Skill missing-skill@latest" {
		t.Fatalf("missing = %#v", missing)
	}
}
