package stageregistry

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSavedWorkNodeImmediatelyHasCurrentSnapshot(t *testing.T) {
	checkSavedWorkNode(t, NewMemory())
}

func TestPostgresSavedWorkNodeSurvivesReloadAndDelete(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkSavedWorkNode(t, repository)
	checkPublicWorkNodeVisibility(t, repository)
}

func checkSavedWorkNode(t *testing.T, registry Service) {
	t.Helper()
	spec := Spec{
		Title:        "Review",
		Model:        "task-default",
		Skills:       []string{},
		MCP:          []string{},
		Subagents:    []SubagentSpec{},
		UnitGate:     "contract-check",
		Timeout:      "45 min",
		Prompt:       "Review the change.",
		AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"},
	}
	request := SaveDraftRequest{WorkspaceID: "saved-node", Name: "example", Scope: ScopePublic, SaveCurrent: true, Spec: spec}
	first, err := registry.SaveDraft(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if first.Scope != ScopePublic || first.WorkspaceID != request.WorkspaceID || first.Tags["latest"] == "" || len(first.Releases) != 1 {
		t.Fatalf("saved node unavailable: %#v", first)
	}
	original := first.Releases[0]
	request.ExpectedRevision, request.Scope, request.Spec.Title = first.Draft.Revision, ScopeWorkspace, "Changed"
	second, err := registry.SaveDraft(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	definitions, err := registry.List(t.Context(), request.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, definition := range definitions {
		if definition.Name != request.Name {
			continue
		}
		found = true
		if definition.Scope != ScopeWorkspace || len(definition.Releases) != 2 || definition.Tags["latest"] == original.Version {
			t.Fatalf("saved update unavailable: %#v", definition)
		}
	}
	if !found {
		t.Fatal("saved node missing after reload")
	}
	stale := DeleteRequest{WorkspaceID: request.WorkspaceID, Name: request.Name, ExpectedDraftRev: first.Draft.Revision, ExpectedTagRev: first.TagRev}
	if err = registry.Delete(t.Context(), stale); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	stale.ExpectedDraftRev, stale.ExpectedTagRev = second.Draft.Revision, second.TagRev
	if err = registry.Delete(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	definitions, err = registry.List(t.Context(), request.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range definitions {
		if definition.Name == request.Name {
			t.Fatal("deleted node resurrected")
		}
	}
	if original.Spec.Title == "Changed" {
		t.Fatal("save/delete mutated existing execution snapshot")
	}
}
