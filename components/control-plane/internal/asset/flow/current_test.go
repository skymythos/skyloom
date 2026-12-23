package flowregistry

import (
	"errors"
	"testing"
)

func TestSavedFlowIsImmediatelyResolvable(t *testing.T) {
	checkSavedFlow(t, NewMemory())
}

func checkSavedFlow(t *testing.T, registry Service) {
	t.Helper()
	request := SaveDraftRequest{WorkspaceID: "saved-flow", Name: "example", Scope: ScopePublic, SaveCurrent: true, Spec: validSpec()}
	first, err := registry.SaveDraft(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.GetPublished(t.Context(), request.WorkspaceID, request.Name)
	if err != nil || len(resolved.Releases) != 1 || resolved.Tags["latest"] == "" || resolved.Scope != ScopePublic {
		t.Fatalf("saved flow is unavailable: %#v %v", resolved, err)
	}
	original := resolved.Releases[0]
	request.ExpectedRevision, request.Scope, request.Spec.Title = first.Draft.Revision, ScopeWorkspace, "Changed"
	second, err := registry.SaveDraft(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = registry.GetPublished(t.Context(), request.WorkspaceID, request.Name)
	if err != nil || len(resolved.Releases) != 2 || resolved.Scope != ScopeWorkspace || resolved.Tags["latest"] == original.Version {
		t.Fatalf("saved update is unavailable: %#v %v", resolved, err)
	}
	for _, release := range resolved.Releases {
		if release.Version == original.Version && (release.Digest != original.Digest || release.Spec.Title != original.Spec.Title) {
			t.Fatal("save rewrote an immutable snapshot")
		}
	}
	stale := DeleteRequest{WorkspaceID: request.WorkspaceID, Name: request.Name, ExpectedDraftRev: first.Draft.Revision, ExpectedTagRev: first.TagRevision}
	if err = registry.Delete(t.Context(), stale); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	stale.ExpectedDraftRev, stale.ExpectedTagRev = second.Draft.Revision, second.TagRevision
	if err = registry.Delete(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.GetPublished(t.Context(), request.WorkspaceID, request.Name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted flow resolved: %v", err)
	}
	if original.Spec.Title == "Changed" {
		t.Fatal("delete mutated existing execution snapshot")
	}
}

func TestSaveCurrentRejectsUnknownScopeWithoutMutation(t *testing.T) {
	registry := NewMemory()
	_, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "w", Name: "example", Scope: "self", SaveCurrent: true, Spec: validSpec()})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("scope: %v", err)
	}
	if _, err = registry.Get(t.Context(), "w", "example"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invalid save created definition: %v", err)
	}
}
