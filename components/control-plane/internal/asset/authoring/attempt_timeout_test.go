package flowdesign

import (
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestExtractedWorkNodePreservesOptionalExecutionTimeout(t *testing.T) {
	for _, timeout := range []string{"", "PT2H"} {
		t.Run(timeout, func(t *testing.T) {
			node := flowspec.WorkNode{Title: "Review", Model: "coding", Prompt: "Review the change", AttemptBudget: executionmanifest.AttemptBudget{Timeout: timeout}, CompletionApproval: &flowspec.CompletionApproval{Timeout: "PT24H"}}
			spec := extractedSpec(node, Provenance{FlowName: "flow", FlowRevision: 1, NodeID: "review", Digest: strings.Repeat("a", 64)})
			if spec.Timeout != timeout || spec.AttemptBudget.Timeout != timeout {
				t.Fatalf("extraction introduced or replaced execution timeout: %#v", spec)
			}
			registry := stageregistry.NewMemory()
			if _, err := registry.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "workspace", Name: "review", Spec: spec}); err != nil {
				t.Fatalf("cannot save extracted WorkNode: %v", err)
			}
		})
	}
}
