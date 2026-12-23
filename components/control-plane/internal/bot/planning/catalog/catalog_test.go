package flowcatalog

import (
	"errors"
	"strings"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestCatalogSearchesPublishedWorkspaceFlowsAndRequiresExactDigest(t *testing.T) {
	flows := flowregistry.NewMemory()
	release := publishFlow(t, flows, "engineering", "retry-delivery", "Retry delivery", "Fix retry handling and prepare a pull request", []string{"tdd"})
	publishFlow(t, flows, "other", "private-retry", "Private retry", "retry", nil)
	catalog, err := New(Config{Flows: flows, WorkNodes: stageregistry.NewMemory()})
	if err != nil {
		t.Fatal(err)
	}
	results, err := catalog.SearchFlowReleases(t.Context(), flowplanner.CatalogSearchRequest{WorkspaceID: "engineering", Query: "retry delivery pull request", Limit: 5, Policy: flowplanner.CapabilityPolicy{Skills: []string{"tdd"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Reference.Name != "retry-delivery" || results[0].Reference.Digest != release.Digest || results[0].Score <= 0.4 || len(results[0].Reasons) == 0 {
		t.Fatalf("results = %#v", results)
	}
	exact, err := catalog.GetFlowRelease(t.Context(), "engineering", results[0].Reference)
	if err != nil || len(exact.WorkNodes) != 1 {
		t.Fatalf("GetFlowRelease() = %#v, %v", exact, err)
	}
	tampered := results[0].Reference
	tampered.Digest = strings.Repeat("f", 64)
	if _, err := catalog.GetFlowRelease(t.Context(), "engineering", tampered); !errors.Is(err, ErrReleaseDigestChanged) {
		t.Fatalf("tampered GetFlowRelease() error = %v", err)
	}
}

func TestCatalogFiltersStagesByPolicyAndReadsExactRelease(t *testing.T) {
	worknodes := stageregistry.NewMemory()
	catalog, err := New(Config{Flows: flowregistry.NewMemory(), WorkNodes: worknodes})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := catalog.ListWorkNodeReleases(t.Context(), "engineering")
	if err != nil || len(empty) != 0 {
		t.Fatalf("ListWorkNodeReleases() on empty workspace = %#v, %v", empty, err)
	}
	for _, item := range []struct {
		name, title, skill, prompt string
	}{
		{"understand-requirement", "理解需求", "skymythos-product-spec", "Interpret every declared input, extract constraints and acceptance criteria."},
		{"implement-change", "实现代码", "skymythos-codegraph", "Implement the responsibility and validate the change."},
	} {
		spec := stageregistry.Spec{Title: item.title, Model: "task-default", Skills: []string{item.skill}, MCP: []string{}, Subagents: []stageregistry.SubagentSpec{}, UnitGate: "contract-check", Timeout: "45 min", Prompt: item.prompt, AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}}
		draft, saveErr := worknodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "engineering", Name: item.name, Spec: spec})
		if saveErr != nil {
			t.Fatal(saveErr)
		}
		if _, pubErr := worknodes.Publish(t.Context(), stageregistry.PublishRequest{WorkspaceID: "engineering", Name: item.name, ExpectedRevision: draft.Draft.Revision, ExpectedTagRev: draft.TagRev, Version: "1.0.0", Notes: "initial", UpdateLatest: true}); pubErr != nil {
			t.Fatal(pubErr)
		}
	}
	all, err := catalog.ListWorkNodeReleases(t.Context(), "engineering")
	if err != nil || len(all) != 2 {
		t.Fatalf("ListWorkNodeReleases() = %#v, %v", all, err)
	}
	results, err := catalog.SearchWorkNodeReleases(t.Context(), flowplanner.CatalogSearchRequest{WorkspaceID: "engineering", Query: "understand requirements constraints", Limit: 10, Policy: flowplanner.CapabilityPolicy{Skills: []string{"skymythos-product-spec"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Reference.Name != "understand-requirement" || results[0].Score <= 0 {
		t.Fatalf("results = %#v", results)
	}
	exact, err := catalog.GetWorkNodeRelease(t.Context(), "engineering", results[0].Reference)
	if err != nil || exact.Reference != results[0].Reference || exact.Prompt == "" {
		t.Fatalf("GetWorkNodeRelease() = %#v, %v", exact, err)
	}
	tampered := results[0].Reference
	tampered.Digest = strings.Repeat("0", 64)
	if _, err := catalog.GetWorkNodeRelease(t.Context(), "engineering", tampered); !errors.Is(err, ErrReleaseDigestChanged) {
		t.Fatalf("tampered GetWorkNodeRelease() error = %v", err)
	}
}

func TestGetFlowReleaseResolvesStageLatestAndHydratesExecutionProfile(t *testing.T) {
	flows, worknodes := flowregistry.NewMemory(), stageregistry.NewMemory()
	stageSpec := stageregistry.Spec{Title: "Review", Model: "task-default", Skills: []string{"code-review@1.0.0"}, MCP: []string{}, UnitGate: "test", Timeout: "30 min", Prompt: "Review v1", AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}}
	draft, err := worknodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "engineering", Name: "tracked-review", SuggestedVersion: "1.0.0", Spec: stageSpec})
	if err != nil {
		t.Fatal(err)
	}
	first, err := worknodes.Publish(t.Context(), stageregistry.PublishRequest{WorkspaceID: "engineering", Name: "tracked-review", ExpectedRevision: draft.Draft.Revision, ExpectedTagRev: draft.TagRev, Version: "1.0.0", Notes: "v1", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	stageSpec.Prompt, stageSpec.Skills = "Review v2", []string{"code-review@latest"}
	draft, err = worknodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "engineering", Name: "tracked-review", BaseVersion: "1.0.0", SuggestedVersion: "1.0.1", Spec: stageSpec})
	if err != nil {
		t.Fatal(err)
	}
	second, err := worknodes.Publish(t.Context(), stageregistry.PublishRequest{WorkspaceID: "engineering", Name: "tracked-review", ExpectedRevision: draft.Draft.Revision, ExpectedTagRev: draft.TagRev, Version: "1.0.1", Notes: "v2", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	flowStage := flowspec.WorkNode{ID: "review", Title: "Review", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: "tracked-review"}, Model: "task-default", Outputs: []string{"review"}}
	definition, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "engineering", Name: "tracked-flow", SuggestedVersion: "1.0.0", Spec: flowregistry.Spec{Title: "Tracked flow", WorkNodes: []flowspec.WorkNode{flowStage}}})
	if err != nil {
		t.Fatal(err)
	}
	definition, err = flows.Publish(t.Context(), flowregistry.PublishRequest{WorkspaceID: "engineering", Name: "tracked-flow", ExpectedRevision: definition.Draft.Revision, ExpectedTagRevision: definition.TagRevision, Version: "1.0.0", Notes: "tracks latest", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := New(Config{Flows: flows, WorkNodes: worknodes})
	reference := flowplanner.ReleaseReference{Name: "tracked-flow", Version: "1.0.0", Digest: definition.Releases[0].Digest}
	resolved, err := catalog.GetFlowRelease(t.Context(), "engineering", reference)
	if err != nil {
		t.Fatal(err)
	}
	got := resolved.WorkNodes[0]
	if got.Template.Version != "1.0.1" || got.Template.Digest != second.Releases[0].Digest || got.Prompt != "Review v2" || len(got.Skills) != 1 || got.Skills[0] != "code-review@latest" {
		t.Fatalf("resolved latest WorkNode = %#v", got)
	}
	_, err = worknodes.MoveTag(t.Context(), stageregistry.MoveTagRequest{WorkspaceID: "engineering", Name: "tracked-review", Tag: "latest", Version: "1.0.0", ExpectedRevision: second.TagRev})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = catalog.GetFlowRelease(t.Context(), "engineering", reference)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.WorkNodes[0].Template.Version != "1.0.0" || resolved.WorkNodes[0].Template.Digest != first.Releases[0].Digest || resolved.WorkNodes[0].Prompt != "Review v1" {
		t.Fatalf("resolved moved latest WorkNode = %#v", resolved.WorkNodes[0])
	}
}

func TestGetFlowReleaseHydratesExactStageAndIgnoresLegacyFlowExecutionProfile(t *testing.T) {
	flows, worknodes := flowregistry.NewMemory(), stageregistry.NewMemory()
	stageSpec := stageregistry.Spec{Title: "Review", Model: "worknode-model", Skills: []string{"code-review@1.0.0"}, MCP: []string{}, UnitGate: "test", Timeout: "30 min", Prompt: "WorkNode release prompt", AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"}}
	draft, err := worknodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "engineering", Name: "exact-review", SuggestedVersion: "1.0.0", Spec: stageSpec})
	if err != nil {
		t.Fatal(err)
	}
	publishedStage, err := worknodes.Publish(t.Context(), stageregistry.PublishRequest{WorkspaceID: "engineering", Name: "exact-review", ExpectedRevision: draft.Draft.Revision, ExpectedTagRev: draft.TagRev, Version: "1.0.0", Notes: "exact", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	stageRelease := publishedStage.Releases[0]
	flowStage := flowspec.WorkNode{ID: "review", Title: "Review", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: "exact-review", Version: "1.0.0", Digest: stageRelease.Digest}, Prompt: "legacy Flow prompt", Model: "legacy-flow-model", Outputs: []string{"review"}, Skills: []string{"legacy-flow-skill@1.0.0"}}
	definition, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "engineering", Name: "exact-flow", SuggestedVersion: "1.0.0", Spec: flowregistry.Spec{Title: "Exact flow", WorkNodes: []flowspec.WorkNode{flowStage}}})
	if err != nil {
		t.Fatal(err)
	}
	definition, err = flows.Publish(t.Context(), flowregistry.PublishRequest{WorkspaceID: "engineering", Name: "exact-flow", ExpectedRevision: definition.Draft.Revision, ExpectedTagRevision: definition.TagRevision, Version: "1.0.0", Notes: "exact", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := New(Config{Flows: flows, WorkNodes: worknodes})
	denied, err := catalog.SearchFlowReleases(t.Context(), flowplanner.CatalogSearchRequest{WorkspaceID: "engineering", Query: "Exact flow", Policy: flowplanner.CapabilityPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range denied {
		if candidate.Reference.Name == "exact-flow" {
			t.Fatalf("SearchFlowReleases returned policy-incompatible template Flow = %#v", candidate)
		}
	}
	resolved, err := catalog.GetFlowRelease(t.Context(), "engineering", flowplanner.ReleaseReference{Name: "exact-flow", Version: "1.0.0", Digest: definition.Releases[0].Digest})
	if err != nil {
		t.Fatal(err)
	}
	got := resolved.WorkNodes[0]
	if got.Template.Version != "1.0.0" || got.Template.Digest != stageRelease.Digest || got.Prompt != "WorkNode release prompt" || got.Model != "worknode-model" || len(got.Skills) != 1 || got.Skills[0] != "code-review@1.0.0" {
		t.Fatalf("resolved exact WorkNode = %#v", got)
	}
}

func publishFlow(t *testing.T, registry *flowregistry.Registry, workspaceID, name, title, description string, skills []string) flowregistry.Release {
	t.Helper()
	worknode := flowspec.WorkNode{ID: "execute", Title: "Execute", Kind: flowspec.WorkNodeGenerated, Prompt: "Execute the frozen task", Model: "catalog-default", Outputs: []string{"result.md"}, Skills: append([]string(nil), skills...)}
	definition, err := registry.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: workspaceID, Name: name, Spec: flowregistry.Spec{Title: title, Description: description, WorkNodes: []flowspec.WorkNode{worknode}}})
	if err != nil {
		t.Fatal(err)
	}
	definition, err = registry.Publish(t.Context(), flowregistry.PublishRequest{WorkspaceID: workspaceID, Name: name, ExpectedRevision: definition.Draft.Revision, ExpectedTagRevision: definition.TagRevision, Version: "1.0.0", Notes: "published for catalog tests", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	return definition.Releases[0]
}
