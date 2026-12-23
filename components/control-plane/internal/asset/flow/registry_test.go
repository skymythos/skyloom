package flowregistry

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestSpecJSONOmitsZeroPolicyForLegacyDigestCompatibility(t *testing.T) {
	legacy := `{"title":"Legacy","worknodes":[{"id":"implement","title":"Implement","kind":"inline","model":"coding","agentRuntime":"codex","outputs":["report.md"]}]}`
	var spec Spec
	if err := json.Unmarshal([]byte(legacy), &spec); err != nil {
		t.Fatal(err)
	}
	content, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != legacy {
		t.Fatalf("spec JSON = %s, want legacy canonical JSON %s", content, legacy)
	}
}

func TestSpecJSONCarriesFlowInputContract(t *testing.T) {
	required := false
	spec := validSpec()
	spec.Inputs = map[string]InputDefinition{
		"request":    {Type: "markdown"},
		"repository": {Type: "git-ref", Required: &required},
	}
	content, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	var restored Spec
	if err = json.Unmarshal(content, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Inputs["request"].Type != "markdown" || restored.Inputs["repository"].Required == nil || *restored.Inputs["repository"].Required {
		t.Fatalf("restored inputs = %#v", restored.Inputs)
	}
}

func TestSpecJSONRejectsObsoleteStagesField(t *testing.T) {
	content := []byte(`{"title":"Legacy","stages":[{"id":"implement","title":"Implement","kind":"generated","model":"coding","prompt":"Implement","outputs":["report.md"]}]}`)
	var spec Spec
	if err := json.Unmarshal(content, &spec); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("json.Unmarshal(stages) error = %v", err)
	}
}

func TestSaveDraftNormalizesOmittedStageVersionToLatest(t *testing.T) {
	registry := NewMemory()
	definition, err := registry.SaveDraft(t.Context(), SaveDraftRequest{
		WorkspaceID: "engineering",
		Name:        "default-latest",
		Spec: Spec{Title: "Default latest", WorkNodes: []flowspec.WorkNode{{
			ID: "review", Title: "Review", Kind: flowspec.WorkNodeTemplate,
			Template: &flowspec.WorkNodeReference{Name: "independent-review"},
			Prompt:   "stale Flow prompt", Model: "stale-flow-model", Outputs: []string{"review"},
			Skills: []string{"stale-flow-skill@1.0.0"},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := definition.Draft.Spec.WorkNodes[0].Template; got.Version != "latest" || got.Digest != "" {
		t.Fatalf("normalized WorkNode reference = %#v", got)
	}
	got := definition.Draft.Spec.WorkNodes[0]
	if got.Prompt != "" || got.Model != "" || len(got.Skills) != 0 {
		t.Fatalf("template invocation retained WorkNode execution profile = %#v", got)
	}
}

func TestRegistryRejectsGeneratedStageWithoutModel(t *testing.T) {
	registry := NewMemory()
	_, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "engineering", Name: "invalid-generated", Spec: Spec{Title: "Invalid generated", WorkNodes: []flowspec.WorkNode{{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement", Outputs: []string{"patch"}}}}})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("SaveDraft(generated without model) error = %v", err)
	}
}

func TestSaveDraftCanonicalizesLegacyWorkNodeKinds(t *testing.T) {
	registry := NewMemory()
	definition, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "engineering", Name: "legacy-kinds", Spec: Spec{Title: "Legacy kinds", WorkNodes: []flowspec.WorkNode{
		{ID: "review", Title: "Review", Template: &flowspec.WorkNodeReference{Name: "independent-review"}, Outputs: []string{"review"}},
		{ID: "deliver", Title: "Deliver", Kind: flowspec.WorkNodeKind("inline"), Prompt: "Deliver", Model: "task-default", DependsOn: []string{"review"}, Outputs: []string{"summary"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := definition.Draft.Spec.WorkNodes; got[0].Kind != flowspec.WorkNodeTemplate || got[1].Kind != flowspec.WorkNodeGenerated {
		t.Fatalf("canonical WorkNode kinds = %#v", got)
	}
}

func TestRegistryDraftReleaseAndTagCAS(t *testing.T) {
	registry := NewMemory()
	request := SaveDraftRequest{WorkspaceID: "payments", Name: "payment-retry", Spec: validSpec(), ExpectedRevision: 0}
	drafted, err := registry.SaveDraft(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if drafted.Scope != ScopeWorkspace || drafted.Draft == nil || drafted.Draft.Revision != 1 {
		t.Fatalf("draft = %#v", drafted)
	}
	if _, err := registry.SaveDraft(t.Context(), request); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale SaveDraft() error = %v", err)
	}
	published, err := registry.Publish(t.Context(), PublishRequest{WorkspaceID: "payments", Name: "payment-retry", Version: "1.0.0", Notes: "initial", ExpectedRevision: 1, ExpectedTagRevision: 0, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	if published.Draft != nil || published.Tags["latest"] != "1.0.0" || len(published.Releases) != 1 || len(published.Releases[0].Digest) != 64 {
		t.Fatalf("published = %#v", published)
	}
	if _, err := registry.MoveTag(t.Context(), MoveTagRequest{WorkspaceID: "payments", Name: "payment-retry", Tag: "stable", Version: "1.0.0", ExpectedTagRevision: 0}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale MoveTag() error = %v", err)
	}
}

func TestSaveDraftConflictDoesNotCreateEmptyDefinition(t *testing.T) {
	registry := NewMemory()
	_, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "payments", Name: "missing-flow", Spec: validSpec(), ExpectedRevision: 7})
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("SaveDraft() error = %v, want ErrRevisionConflict", err)
	}
	if _, err = registry.Get(t.Context(), "payments", "missing-flow"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get() error = %v, want ErrNotFound", err)
	}
}

func validSpec() Spec {
	return Spec{Title: "Payment retry", WorkNodes: []flowspec.WorkNode{{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement retry", Model: "coding", Outputs: []string{"patch"}}}}
}
