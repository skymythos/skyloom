package flowcatalog

import (
	"errors"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestSavedPublicFlowResolvesAndFreezesPublicNodeSource(t *testing.T) {
	flows, nodes := flowregistry.NewMemory(), stageregistry.NewMemory()
	nodeRequest := stageregistry.SaveDraftRequest{WorkspaceID: "node-origin", Name: "public-review", Scope: stageregistry.ScopePublic, SaveCurrent: true, Spec: stageregistry.Spec{Title: "Review", Model: "task-default", UnitGate: "test", Timeout: "1m", Prompt: "Review original", AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}}}
	node, err := nodes.SaveDraft(t.Context(), nodeRequest)
	if err != nil {
		t.Fatal(err)
	}
	flowRequest := flowregistry.SaveDraftRequest{WorkspaceID: "flow-origin", Name: "public-flow", Scope: flowregistry.ScopePublic, SaveCurrent: true, Spec: flowregistry.Spec{Title: "Public flow", WorkNodes: []flowspec.WorkNode{{ID: "review", Title: "Review", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: node.Name}, Outputs: []string{"result"}}}}}
	flow, err := flows.SaveDraft(t.Context(), flowRequest)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := New(Config{Flows: flows, WorkNodes: nodes})
	if err != nil {
		t.Fatal(err)
	}
	reference := flowplanner.ReleaseReference{Name: flow.Name, Version: flow.Tags["latest"], Digest: flow.Releases[0].Digest}
	resolved, err := catalog.GetFlowRelease(t.Context(), "consumer", reference)
	if err != nil {
		t.Fatal(err)
	}
	frozen := resolved.WorkNodes[0]
	if resolved.Reference.WorkspaceID != "flow-origin" || frozen.Template.WorkspaceID != "node-origin" || frozen.Template.Digest != node.Releases[0].Digest || frozen.Prompt != "Review original" {
		t.Fatalf("source/hash were not frozen: %#v %#v", resolved.Reference, frozen)
	}
	nodeRequest.ExpectedRevision, nodeRequest.Spec.Prompt = node.Draft.Revision, "Review changed"
	if _, err = nodes.SaveDraft(t.Context(), nodeRequest); err != nil {
		t.Fatal(err)
	}
	if frozen.Prompt != "Review original" || frozen.Template.Digest != node.Releases[0].Digest {
		t.Fatal("saving public node changed frozen content")
	}
	other := nodeRequest
	other.WorkspaceID, other.ExpectedRevision = "another-origin", 0
	if _, err = nodes.SaveDraft(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.GetFlowRelease(t.Context(), "consumer", reference); !errors.Is(err, stageregistry.ErrAmbiguous) {
		t.Fatalf("public name collision silently resolved: %v", err)
	}
}

func TestPublicFlowExactSourceDoesNotSelectAnotherWorkspace(t *testing.T) {
	flows := flowregistry.NewMemory()
	first := publishFlow(t, flows, "first", "shared", "Shared", "Public flow", nil)
	for _, source := range []string{"first", "second"} {
		if source == "second" {
			publishFlow(t, flows, source, "shared", "Shared", "Public flow", nil)
		}
		definition, err := flows.Get(t.Context(), source, "shared")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: source, Name: "shared", Scope: flowregistry.ScopePublic, SaveCurrent: true, Spec: definition.Releases[0].Spec}); err != nil {
			t.Fatal(err)
		}
	}
	catalog, _ := New(Config{Flows: flows, WorkNodes: stageregistry.NewMemory()})
	ref := flowplanner.ReleaseReference{Name: "shared", Version: first.Version, Digest: first.Digest}
	if _, err := catalog.GetFlowRelease(t.Context(), "consumer", ref); !errors.Is(err, flowregistry.ErrAmbiguous) {
		t.Fatalf("ambiguous public Flow: %v", err)
	}
	ref.WorkspaceID = "first"
	selected, err := catalog.GetFlowRelease(t.Context(), "consumer", ref)
	if err != nil || selected.Reference.WorkspaceID != "first" {
		t.Fatalf("explicit public origin: %#v %v", selected, err)
	}
}
