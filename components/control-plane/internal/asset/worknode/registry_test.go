package stageregistry

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func testWorkNodeSpec() Spec {
	return Spec{
		Title:        "独立审查",
		Model:        "task-default",
		Skills:       []string{"skymythos-code-review"},
		MCP:          []string{},
		Subagents:    []SubagentSpec{},
		UnitGate:     "contract-check",
		Timeout:      "45 min",
		Prompt:       "Review the declared inputs independently.",
		AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"},
	}
}

func saveAndPublishWorkNode(t *testing.T, registry Service, workspaceID, name, version string) Definition {
	t.Helper()
	draft, err := registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: workspaceID, Name: name, Spec: testWorkNodeSpec()})
	if err != nil {
		t.Fatal(err)
	}
	published, err := registry.Publish(context.Background(), PublishRequest{
		WorkspaceID:      workspaceID,
		Name:             name,
		ExpectedRevision: draft.Draft.Revision,
		ExpectedTagRev:   draft.TagRev,
		Version:          version,
		Notes:            "initial",
		UpdateLatest:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return published
}

func TestEmptyWorkspaceStartsWithoutSeededWorkNodes(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	definitions, err := registry.List(context.Background(), "platform-engineering")
	if err != nil || len(definitions) != 0 {
		t.Fatalf("List() = %#v, %v; want empty workspace", definitions, err)
	}
}

func TestEmptyCapabilitiesSerializeAsArrays(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	spec := testWorkNodeSpec()
	spec.Skills = nil
	spec.MCP = nil
	spec.Subagents = nil
	draft, err := registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: "empty-capabilities", Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(draft)
	if !strings.Contains(string(payload), `"skills":[]`) || !strings.Contains(string(payload), `"mcp":[]`) || !strings.Contains(string(payload), `"subagents":[]`) {
		t.Fatalf("empty capabilities encoded as %s", payload)
	}
}

func TestWorkNodeDescriptionPersistsThroughDraftAndRelease(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	spec := testWorkNodeSpec()
	spec.Description = "Use this node to review a change."
	draft, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "description-test", Name: "review-description", Spec: spec})
	if err != nil || draft.Draft == nil || draft.Draft.Spec.Description != spec.Description {
		t.Fatalf("SaveDraft() = %#v, %v", draft.Draft, err)
	}
	published, err := registry.Publish(t.Context(), PublishRequest{WorkspaceID: "description-test", Name: "review-description", ExpectedRevision: draft.Draft.Revision, ExpectedTagRev: draft.TagRev, Version: "1.0.0", Notes: "initial", UpdateLatest: true})
	if err != nil || len(published.Releases) != 1 || published.Releases[0].Spec.Description != spec.Description {
		t.Fatalf("Publish() = %#v, %v", published.Releases, err)
	}
	encoded, err := json.Marshal(published.Releases[0].Spec)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Spec
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.Description != spec.Description {
		t.Fatalf("description JSON round trip = %#v, %v", decoded, err)
	}
	spec.Description = ""
	encoded, err = json.Marshal(spec)
	if err != nil || strings.Contains(string(encoded), `"description"`) {
		t.Fatalf("legacy spec JSON = %s, %v", encoded, err)
	}
}

func TestDraftValidatesStructuredSubagents(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	spec := testWorkNodeSpec()
	spec.AllowSubagents = true
	spec.Subagents = []SubagentSpec{{Name: "security-reviewer", Model: "task-default", Prompt: "Review the change independently."}}
	definition, err := registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: "delegated-worknode", Spec: spec})
	if err != nil || definition.Draft == nil || len(definition.Draft.Spec.Subagents) != 1 {
		t.Fatalf("SaveDraft() = %#v, %v", definition.Draft, err)
	}

	spec.Subagents = append(spec.Subagents, spec.Subagents[0])
	if _, err := registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: "invalid-delegation", Spec: spec}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate subagent SaveDraft() error = %v, want ErrInvalid", err)
	}
}

func TestDraftAcceptsCapabilityTemplateWithoutContracts(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	definition, err := registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: "capability-only", Spec: testWorkNodeSpec()})
	if err != nil || definition.Draft == nil {
		t.Fatalf("SaveDraft() = %#v, %v; capability templates must not require Flow contracts", definition.Draft, err)
	}
}

func TestDraftRejectsUnknownAgentRuntime(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	spec := testWorkNodeSpec()
	spec.AgentRuntime.Name = "shell-command"
	if _, err := registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: "invalid-runtime", Spec: spec}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SaveDraft() error = %v, want ErrInvalid", err)
	}
}

func TestDraftPublishAndMoveLatest(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	base := saveAndPublishWorkNode(t, registry, "platform-engineering", "review-node", "1.0.0")
	latest := base.Tags["latest"]
	release := base.Releases[0]
	draft, err := registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: base.Name, BaseVersion: latest, Spec: release.Spec})
	if err != nil || draft.Draft == nil || draft.Draft.Revision != 1 {
		t.Fatalf("SaveDraft() = %#v, %v", draft.Draft, err)
	}
	published, err := registry.Publish(context.Background(), PublishRequest{WorkspaceID: "platform-engineering", Name: base.Name, ExpectedRevision: 1, ExpectedTagRev: base.TagRev, Version: "9.0.0", Notes: "test", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	if published.Tags["latest"] != "9.0.0" || published.Draft != nil || published.Releases[0].Digest == "" {
		t.Fatalf("Publish() = %#v", published)
	}
	moved, err := registry.MoveTag(context.Background(), MoveTagRequest{WorkspaceID: "platform-engineering", Name: base.Name, Tag: "latest", Version: latest, ExpectedRevision: published.TagRev})
	if err != nil || moved.Tags["latest"] != latest {
		t.Fatalf("MoveTag() = %#v, %v", moved.Tags, err)
	}
}

func TestPublishedVersionCannotBeOverwritten(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	base := saveAndPublishWorkNode(t, registry, "platform-engineering", "review-node", "1.0.0")
	_, _ = registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: base.Name, Spec: base.Releases[0].Spec})
	_, err := registry.Publish(context.Background(), PublishRequest{WorkspaceID: "platform-engineering", Name: base.Name, ExpectedRevision: 1, ExpectedTagRev: base.TagRev, Version: base.Releases[0].Version, Notes: "duplicate", UpdateLatest: true})
	if !errors.Is(err, ErrVersionExists) {
		t.Fatalf("Publish() error = %v, want ErrVersionExists", err)
	}
}

func TestDeleteRemovesPublishedDefinitionAndRejectsStaleRevisions(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	selected := saveAndPublishWorkNode(t, registry, "platform-engineering", "review-node", "1.0.0")

	err := registry.Delete(context.Background(), DeleteRequest{WorkspaceID: "platform-engineering", Name: selected.Name, ExpectedTagRev: selected.TagRev + 1})
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale Delete() error = %v, want ErrRevisionConflict", err)
	}
	if err = registry.Delete(context.Background(), DeleteRequest{WorkspaceID: "platform-engineering", Name: selected.Name, ExpectedTagRev: selected.TagRev}); err != nil {
		t.Fatal(err)
	}
	remaining, err := registry.List(context.Background(), "platform-engineering")
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range remaining {
		if definition.Name == selected.Name {
			t.Fatalf("deleted WorkNode %q was returned by List()", selected.Name)
		}
	}
}

func TestWorkspaceDefinitionsAreIsolated(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	spec := testWorkNodeSpec()
	spec.Title = "Workspace A only"
	_, err := registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "workspace-a", Name: "private-review", Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	second, _ := registry.List(context.Background(), "workspace-b")
	for _, definition := range second {
		if definition.Name == "private-review" {
			t.Fatal("workspace-b unexpectedly contains workspace-a worknode")
		}
	}
}

func TestDraftRevisionUsesOptimisticConcurrency(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	base := saveAndPublishWorkNode(t, registry, "platform-engineering", "review-node", "1.0.0")
	_, _ = registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: base.Name, Spec: base.Releases[0].Spec})
	_, err := registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: base.Name, ExpectedRevision: 0, Spec: base.Releases[0].Spec})
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("SaveDraft() error = %v, want ErrRevisionConflict", err)
	}
}

func TestSaveDraftConflictDoesNotCreateEmptyDefinition(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	spec := Spec{Title: "Private review", Model: "GPT-5.3 Codex", UnitGate: "contract-check", Timeout: "45 min", Prompt: "Review the change."}
	_, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "workspace-a", Name: "missing-worknode", ExpectedRevision: 7, Spec: spec})
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("SaveDraft() error = %v, want ErrRevisionConflict", err)
	}
	definitions, err := registry.List(t.Context(), "workspace-a")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	for _, definition := range definitions {
		if definition.Name == "missing-worknode" {
			t.Fatalf("stale CAS created empty definition: %#v", definition)
		}
	}
}

func TestSaveDraftNormalizesVersionMetadata(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	spec := Spec{Title: "Private review", Model: "GPT-5.3 Codex", UnitGate: "contract-check", Timeout: "45 min", Prompt: "Review the change."}
	definition, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "workspace-a", Name: "normalized-worknode", BaseVersion: " 1.0.0 ", SuggestedVersion: "1.1.0", Spec: spec})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if definition.Draft == nil || definition.Draft.BaseVersion != "1.0.0" || definition.Draft.SuggestedVersion != "1.1.0" {
		t.Fatalf("SaveDraft() draft = %#v", definition.Draft)
	}
}

func TestPublishLatestUsesTagOptimisticConcurrency(t *testing.T) {
	t.Parallel()
	registry := NewMemory()
	base := saveAndPublishWorkNode(t, registry, "platform-engineering", "review-node", "1.0.0")
	_, _ = registry.SaveDraft(context.Background(), SaveDraftRequest{WorkspaceID: "platform-engineering", Name: base.Name, Spec: base.Releases[0].Spec})
	_, err := registry.Publish(context.Background(), PublishRequest{WorkspaceID: "platform-engineering", Name: base.Name, ExpectedRevision: 1, ExpectedTagRev: base.TagRev + 1, Version: "9.0.0", Notes: "stale tag", UpdateLatest: true})
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("Publish() error = %v, want ErrRevisionConflict", err)
	}
}
