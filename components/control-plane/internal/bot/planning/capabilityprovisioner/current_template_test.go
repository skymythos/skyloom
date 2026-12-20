package capabilityprovisioner

import (
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestPrepareKeepsFrozenTemplateAfterSourceVisibilityChangesAndDeletion(t *testing.T) {
	nodes := stageregistry.NewMemory()
	request, definition := frozenPublicTemplate(t, nodes)
	provisioner, _ := newProvisioner(t, nil)
	provisioner.worknodes = nodes
	assertPrepared := func() {
		t.Helper()
		result, err := provisioner.Prepare(t.Context(), platformAdmin(), request)
		if err != nil || len(result.Lock.Skills) != 1 || result.Lock.Skills[0].SkillName != "tdd" {
			t.Fatalf("frozen template is unavailable: %#v %v", result, err)
		}
	}
	assertPrepared()
	private, err := nodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: definition.WorkspaceID, Name: definition.Name, Scope: stageregistry.ScopeWorkspace, ExpectedRevision: definition.Draft.Revision, SaveCurrent: true, Spec: definition.Draft.Spec})
	if err != nil {
		t.Fatal(err)
	}
	assertPrepared()
	if err = nodes.Delete(t.Context(), stageregistry.DeleteRequest{WorkspaceID: private.WorkspaceID, Name: private.Name, ExpectedDraftRev: private.Draft.Revision, ExpectedTagRev: private.TagRev}); err != nil {
		t.Fatal(err)
	}
	assertPrepared()
	request.FrozenFlow.WorkNodes[0].Skills = nil
	if _, err = provisioner.Prepare(t.Context(), platformAdmin(), request); err == nil {
		t.Fatal("tampered frozen template was accepted")
	}
}

func frozenPublicTemplate(t *testing.T, nodes *stageregistry.Memory) (Request, stageregistry.Definition) {
	t.Helper()
	definition, err := nodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "origin", Name: "shared-review", Scope: stageregistry.ScopePublic, SaveCurrent: true, Spec: stageregistry.Spec{Title: "Review", Prompt: "Review", Model: "coding", UnitGate: "test", Timeout: "1m", Skills: []string{"tdd"}, AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}}})
	if err != nil {
		t.Fatal(err)
	}
	release := definition.Releases[0]
	worknode := flowspec.WorkNode{ID: "review", Title: "Review", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{WorkspaceID: definition.WorkspaceID, Name: definition.Name, Version: release.Version, Digest: release.Digest}, Prompt: release.Spec.Prompt, Model: "coding", Outputs: []string{"result"}, Skills: release.Spec.Skills}
	planner, err := flowplanner.New(flowplanner.Config{Agent: capabilityPlannerAgent{proposal: flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "Frozen public template", Confidence: 1, Risk: flowplanner.RiskLow, WorkNodes: []flowspec.WorkNode{worknode}}}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := planner.Plan(t.Context(), flowplanner.Request{TaskID: "task-frozen-template", WorkspaceID: "engineering", Intent: "Review", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"tdd"}}})
	if err != nil {
		t.Fatal(err)
	}
	return Request{TaskID: snapshot.TaskID, WorkspaceID: snapshot.WorkspaceID, FrozenFlow: &snapshot}, definition
}
