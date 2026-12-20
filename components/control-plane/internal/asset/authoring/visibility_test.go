package flowdesign

import (
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestDesignApplySelectsLocalNodeBeforePublicNamesake(t *testing.T) {
	nodes := stageregistry.NewMemory()
	seedDesignNode(t, nodes, "a-origin", "review")
	local := seedDesignNode(t, nodes, "z-consumer", "review")
	title := "Local updated"
	service := New(flowregistry.NewMemory(), nodes)
	result, err := service.ApplyWorkNodeChanges(t.Context(), Actor{ID: "member", Kind: ActorHuman}, ApplyWorkNodeChangesRequest{WorkspaceID: local.WorkspaceID, Name: local.Name, BaseRevision: local.Draft.Revision, IdempotencyKey: "local-apply", Operations: []WorkNodeOperation{{Op: "worknode.setInstructions", Title: &title}}})
	if err != nil || result.Definition.WorkspaceID != local.WorkspaceID || result.Definition.Draft.Spec.Title != title || result.Definition.Tags["latest"] == "" {
		t.Fatalf("local design save failed: %#v %v", result, err)
	}
}

func TestExtractAllowsLocalNameMatchingPublicSource(t *testing.T) {
	nodes, flows := stageregistry.NewMemory(), flowregistry.NewMemory()
	seedDesignNode(t, nodes, "a-origin", "review")
	definition, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "z-consumer", Name: "delivery", Spec: flowregistry.Spec{Title: "Delivery", WorkNodes: []flowspec.WorkNode{{ID: "review", Title: "Review", Kind: flowspec.WorkNodeGenerated, Prompt: "Review local", Model: "coding", Outputs: []string{"result"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := New(flows, nodes).ExtractWorkNode(t.Context(), Actor{ID: "member", Kind: ActorHuman}, ExtractRequest{WorkspaceID: "z-consumer", FlowName: definition.Name, BaseRevision: definition.Draft.Revision, NodeID: "review", WorkNodeName: "review", IdempotencyKey: "local-extract"})
	if err != nil || result.Definition.WorkspaceID != "z-consumer" || result.Definition.Tags["latest"] == "" {
		t.Fatalf("public namesake blocked local extraction: %#v %v", result, err)
	}
}

func seedDesignNode(t *testing.T, nodes *stageregistry.Memory, workspaceID, name string) stageregistry.Definition {
	t.Helper()
	definition, err := nodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: workspaceID, Name: name, Scope: stageregistry.ScopePublic, SaveCurrent: true, Spec: stageregistry.Spec{Title: "Review", Prompt: "Review", Model: "coding", UnitGate: "test", Timeout: "1m", AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}}})
	if err != nil {
		t.Fatal(err)
	}
	return definition
}
