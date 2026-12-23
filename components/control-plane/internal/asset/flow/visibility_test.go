package flowregistry

import (
	"errors"
	"testing"
)

func TestMemoryPublicFlowDiscoveryAndResolution(t *testing.T) {
	checkPublicFlowVisibility(t, NewMemory())
}

func checkPublicFlowVisibility(t *testing.T, registry Service) {
	t.Helper()
	save := func(workspace string, scope Scope, revision uint64) Definition {
		t.Helper()
		definition, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: workspace, Name: "shared-flow", Scope: scope, SaveCurrent: true, ExpectedRevision: revision, Spec: validSpec()})
		if err != nil {
			t.Fatal(err)
		}
		return definition
	}
	first := save("origin-a", ScopePublic, 0)
	save("hidden-origin", ScopeWorkspace, 0)
	definitions, err := registry.List(t.Context(), "consumer")
	if err != nil || len(definitions) != 1 || definitions[0].WorkspaceID != "origin-a" || definitions[0].Draft != nil {
		t.Fatalf("public discovery leaked private or draft content: %#v %v", definitions, err)
	}
	resolved, err := registry.GetPublished(t.Context(), "consumer", "shared-flow")
	if err != nil || resolved.WorkspaceID != "origin-a" || resolved.Tags["latest"] != first.Tags["latest"] {
		t.Fatalf("public fallback: %#v %v", resolved, err)
	}
	save("origin-b", ScopePublic, 0)
	if _, err = registry.Get(t.Context(), "consumer", "shared-flow"); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("ambiguous public origin: %v", err)
	}
	local := save("consumer", ScopeWorkspace, 0)
	resolved, err = registry.GetPublished(t.Context(), "consumer", "shared-flow")
	if err != nil || resolved.WorkspaceID != "consumer" {
		t.Fatalf("local priority: %#v %v", resolved, err)
	}
	if err = registry.Delete(t.Context(), DeleteRequest{WorkspaceID: "consumer", Name: local.Name, ExpectedDraftRev: local.Draft.Revision, ExpectedTagRev: local.TagRevision}); err != nil {
		t.Fatal(err)
	}
	save("origin-a", ScopeWorkspace, first.Draft.Revision)
	resolved, err = registry.GetPublished(t.Context(), "consumer", "shared-flow")
	if err != nil || resolved.WorkspaceID != "origin-b" {
		t.Fatalf("public-to-private did not revoke fallback: %#v %v", resolved, err)
	}
	if _, err = registry.Get(t.Context(), "consumer", "private-only"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private content exposed: %v", err)
	}
}
