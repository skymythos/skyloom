package stageregistry

import (
	"errors"
	"testing"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestMemoryPublicWorkNodeDiscoveryAndResolution(t *testing.T) {
	checkPublicWorkNodeVisibility(t, NewMemory())
}

func checkPublicWorkNodeVisibility(t *testing.T, registry Service) {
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
	save := func(source string, scope Scope, expected uint64) Definition {
		t.Helper()
		definition, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: source, Name: "shared-node", Scope: scope, SaveCurrent: true, ExpectedRevision: expected, Spec: spec})
		if err != nil {
			t.Fatal(err)
		}
		return definition
	}
	selectNode := func(source string) (Definition, error) {
		values, err := registry.List(t.Context(), "consumer")
		if err != nil {
			return Definition{}, err
		}
		for _, value := range values {
			if value.WorkspaceID != "consumer" && (value.Scope != ScopePublic || value.Draft != nil) {
				t.Fatal("foreign private or mutable draft exposed")
			}
		}
		return SelectDefinition(values, "consumer", "shared-node", source)
	}
	first := save("origin-a", ScopePublic, 0)
	save("hidden-origin", ScopeWorkspace, 0)
	selected, err := selectNode("")
	if err != nil || selected.WorkspaceID != "origin-a" {
		t.Fatalf("public fallback: %#v %v", selected, err)
	}
	save("origin-b", ScopePublic, 0)
	if _, err = selectNode(""); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("ambiguous origin: %v", err)
	}
	selected, err = selectNode("origin-a")
	if err != nil || selected.WorkspaceID != "origin-a" {
		t.Fatalf("explicit source: %#v %v", selected, err)
	}
	save("consumer", ScopeWorkspace, 0)
	selected, err = selectNode("")
	if err != nil || selected.WorkspaceID != "consumer" {
		t.Fatalf("local priority: %#v %v", selected, err)
	}
	save("origin-a", ScopeWorkspace, first.Draft.Revision)
	if _, err = selectNode("origin-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private origin remains readable: %v", err)
	}
}
