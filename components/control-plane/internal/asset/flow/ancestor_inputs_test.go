package flowregistry

import (
	"errors"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestPublishedSpecRequiresAncestorArtifact(t *testing.T) {
	spec := Spec{Title: "Ancestor input", WorkNodes: []flowspec.WorkNode{
		{ID: "a", Title: "A", Kind: flowspec.WorkNodeGenerated, Prompt: "A", Model: "coding", Outputs: []string{"report"}},
		{ID: "b", Title: "B", Kind: flowspec.WorkNodeGenerated, Prompt: "B", Model: "coding", DependsOn: []string{"a"}, Outputs: []string{"result"}},
		{ID: "c", Title: "C", Kind: flowspec.WorkNodeGenerated, Prompt: "C", Model: "coding", DependsOn: []string{"b"}, Inputs: []string{"a.report"}, Outputs: []string{"result"}},
	}}
	if !ValidateSpec(spec) {
		t.Fatal("valid ancestor input rejected")
	}
	for _, input := range []string{"c.result", "a.missing", "missing.report", "report"} {
		spec.WorkNodes[2].Inputs = []string{input}
		if ValidateSpec(spec) {
			t.Fatalf("accepted %q", input)
		}
	}
	spec.WorkNodes[2].Inputs = []string{"a.report"}
	spec.WorkNodes[2].DependsOn = nil
	if ValidateSpec(spec) {
		t.Fatal("accepted unordered producer")
	}
}

func TestDraftCanSaveUnresolvedInputButCannotPublish(t *testing.T) {
	registry := NewMemory()
	spec := validSpec()
	spec.WorkNodes[0].Inputs = []string{"unresolved.report"}
	draft, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "workspace-a", Name: "editing", Spec: spec})
	if err != nil {
		t.Fatalf("incomplete input must remain editable: %v", err)
	}
	_, err = registry.Publish(t.Context(), PublishRequest{WorkspaceID: "workspace-a", Name: "editing", Version: "1.0.0", Notes: "Verify input bindings", ExpectedRevision: draft.Draft.Revision})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("published unresolved input: %v", err)
	}
	stored, err := registry.Get(t.Context(), "workspace-a", "editing")
	if err != nil || len(stored.Releases) != 0 || stored.Draft.Revision != draft.Draft.Revision {
		t.Fatalf("failed publish changed draft/release: %+v, %v", stored, err)
	}
	spec.WorkNodes[0].Inputs = []string{"task.input"}
	draft, err = registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "workspace-a", Name: "editing", Spec: spec, ExpectedRevision: stored.Draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	published, err := registry.Publish(t.Context(), PublishRequest{WorkspaceID: "workspace-a", Name: "editing", Version: "1.0.0", Notes: "Verify input bindings", ExpectedRevision: draft.Draft.Revision})
	if err != nil || len(published.Releases) != 1 {
		t.Fatalf("corrected input could not publish: %+v, %v", published, err)
	}
}
