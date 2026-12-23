package planningasset

import (
	"errors"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/catalog"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestSearchReturnsOnlyAuthorizedPublishedLatestReleases(t *testing.T) {
	t.Parallel()
	service, flows, worknodes, capabilities := newFixture(t)
	publishFlow(t, flows, "engineering", "delivery", "1.0.0", "Delivery v1")
	latestFlow := publishFlow(t, flows, "engineering", "delivery", "1.1.0", "Delivery v2")
	publishFlow(t, flows, "other", "other-flow", "1.0.0", "Other")
	publishWorkNode(t, worknodes, "engineering", "delivery-node", "1.0.0", "Delivery node v1")
	latestWorkNode := publishWorkNode(t, worknodes, "engineering", "delivery-node", "1.1.0", "Delivery node v2")
	storeCapability(t, capabilities, capabilityregistry.Capability{
		ID: "skill-review", Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindSkill, Name: "review", DisplayName: "Review",
		Releases: []capabilityregistry.Release{{Version: "1.0.0", SHA256: digest("1"), ManifestSHA: digest("a"), Manifest: manifest(capabilityregistry.KindSkill, "review", "1.0.0")}, {Version: "1.1.0", SHA256: digest("2"), ManifestSHA: digest("b"), Manifest: manifest(capabilityregistry.KindSkill, "review", "1.1.0")}},
		Tags:     map[string]string{"latest": "1.1.0"}, TagRevision: 2,
	})
	storeCapability(t, capabilities, capabilityregistry.Capability{
		ID: "mcp-draft", Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "engineering", Kind: capabilityregistry.KindMCP, Name: "draft-only", DisplayName: "Draft only",
		Draft: &capabilityregistry.Draft{Revision: 1}, Tags: map[string]string{},
	})

	principal := member("engineering")
	tests := []struct {
		kind       Kind
		wantName   string
		wantVer    string
		wantDigest string
	}{
		{KindFlow, "delivery", "1.1.0", latestFlow.Digest},
		{KindWorkNode, "delivery-node", "1.1.0", latestWorkNode.Digest},
		{KindSkill, "review", "1.1.0", digest("2")},
	}
	for _, test := range tests {
		test := test
		t.Run(string(test.kind), func(t *testing.T) {
			results, err := service.Search(t.Context(), principal, SearchRequest{WorkspaceID: "engineering", Kind: test.kind, Query: "delivery review", Limit: 20})
			if err != nil {
				t.Fatal(err)
			}
			result, ok := findSummary(results, test.wantName)
			if !ok {
				t.Fatalf("Search() = %#v, want %s", results, test.wantName)
			}
			if result.Reference.Kind != test.kind || result.Reference.Version != test.wantVer || result.Reference.Digest != test.wantDigest {
				t.Fatalf("reference = %#v", result.Reference)
			}
		})
	}

	drafts, err := service.Search(t.Context(), principal, SearchRequest{WorkspaceID: "engineering", Kind: KindMCP})
	if err != nil {
		t.Fatal(err)
	}
	if _, found := findSummary(drafts, "draft-only"); found {
		t.Fatalf("Search() exposed draft-only MCP: %#v", drafts)
	}
	if _, err := service.Search(t.Context(), member("other"), SearchRequest{WorkspaceID: "engineering", Kind: KindFlow}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-workspace Search() error = %v, want ErrForbidden", err)
	}
}

func TestGetUsesExactReferenceAndProjectsStageAsWorkNode(t *testing.T) {
	t.Parallel()
	service, _, worknodes, _ := newFixture(t)
	release := publishWorkNode(t, worknodes, "engineering", "review-node", "1.0.0", "Review changes")
	reference := Reference{Kind: KindWorkNode, Name: "review-node", Version: release.Version, Digest: release.Digest}

	detail, err := service.Get(t.Context(), member("engineering"), GetRequest{WorkspaceID: "engineering", Reference: reference})
	if err != nil {
		t.Fatal(err)
	}
	if detail.Reference != reference || detail.KindLabel != "worknode" || !strings.Contains(string(detail.Content), `"prompt":"Review changes"`) {
		t.Fatalf("Get() = %#v", detail)
	}

	tampered := reference
	tampered.Digest = digest("f")
	if _, err := service.Get(t.Context(), member("engineering"), GetRequest{WorkspaceID: "engineering", Reference: tampered}); !errors.Is(err, ErrDigestChanged) {
		t.Fatalf("tampered Get() error = %v, want ErrDigestChanged", err)
	}
}

func TestCapabilityGetReauthorizesTheCurrentPrincipal(t *testing.T) {
	t.Parallel()
	service, _, _, capabilities := newFixture(t)
	storeCapability(t, capabilities, capabilityregistry.Capability{
		ID: "workspace-mcp", Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "engineering", Kind: capabilityregistry.KindMCP, Name: "issue-tracker", DisplayName: "Issue tracker",
		Releases: []capabilityregistry.Release{{Version: "2.0.0", SHA256: digest("3"), ManifestSHA: digest("c"), Manifest: manifest(capabilityregistry.KindMCP, "issue-tracker", "2.0.0")}},
		Tags:     map[string]string{"latest": "2.0.0"}, TagRevision: 1,
	})
	reference := Reference{Kind: KindMCP, Name: "issue-tracker", Version: "2.0.0", Digest: digest("3")}

	if _, err := service.Get(t.Context(), member("other"), GetRequest{WorkspaceID: "engineering", Reference: reference}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-workspace Get() error = %v, want ErrForbidden", err)
	}
	detail, err := service.Get(t.Context(), member("engineering"), GetRequest{WorkspaceID: "engineering", Reference: reference})
	if err != nil {
		t.Fatal(err)
	}
	if detail.Scope != ScopeWorkspace || detail.WorkspaceID != "engineering" || !strings.Contains(string(detail.Content), "issue-tracker") {
		t.Fatalf("Get() = %#v", detail)
	}
}

func TestToolProjectionExposesFourTypedSearchAndGetPairs(t *testing.T) {
	t.Parallel()
	service, flows, worknodes, capabilities := newFixture(t)
	flow := publishFlow(t, flows, "engineering", "delivery", "1.0.0", "Delivery")
	workNode := publishWorkNode(t, worknodes, "engineering", "delivery-node", "1.0.0", "Deliver")
	storeCapability(t, capabilities, capabilityregistry.Capability{
		Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindSkill, Name: "review", DisplayName: "Review",
		Releases: []capabilityregistry.Release{{Version: "1.0.0", SHA256: digest("4"), ManifestSHA: digest("d"), Manifest: manifest(capabilityregistry.KindSkill, "review", "1.0.0")}}, Tags: map[string]string{"latest": "1.0.0"},
	})
	storeCapability(t, capabilities, capabilityregistry.Capability{
		Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindMCP, Name: "issues", DisplayName: "Issues",
		Releases: []capabilityregistry.Release{{Version: "1.0.0", SHA256: digest("5"), ManifestSHA: digest("e"), Manifest: manifest(capabilityregistry.KindMCP, "issues", "1.0.0")}}, Tags: map[string]string{"latest": "1.0.0"},
	})
	projection, err := NewToolProjection(service)
	if err != nil {
		t.Fatal(err)
	}
	principal := member("engineering")

	flowResults, err := projection.SearchFlows(t.Context(), principal, ToolSearchRequest{WorkspaceID: "engineering", Query: "delivery"})
	if err != nil || len(flowResults) != 1 || flowResults[0].Reference.Kind != KindFlow {
		t.Fatalf("SearchFlows() = %#v, %v", flowResults, err)
	}
	if _, err := projection.GetFlow(t.Context(), principal, toolGet("engineering", "delivery", flow.Version, flow.Digest)); err != nil {
		t.Fatalf("GetFlow() = %v", err)
	}
	workNodeResults, err := projection.SearchWorkNodes(t.Context(), principal, ToolSearchRequest{WorkspaceID: "engineering", Query: "delivery-node"})
	workNodeSummary, workNodeFound := findSummary(workNodeResults, "delivery-node")
	if err != nil || !workNodeFound || workNodeSummary.Reference.Kind != KindWorkNode {
		t.Fatalf("SearchWorkNodes() = %#v, %v", workNodeResults, err)
	}
	if _, err := projection.GetWorkNode(t.Context(), principal, toolGet("engineering", "delivery-node", workNode.Version, workNode.Digest)); err != nil {
		t.Fatalf("GetWorkNode() = %v", err)
	}
	skillResults, err := projection.SearchSkills(t.Context(), principal, ToolSearchRequest{WorkspaceID: "engineering", Query: "review"})
	if err != nil || len(skillResults) != 1 || skillResults[0].Reference.Kind != KindSkill {
		t.Fatalf("SearchSkills() = %#v, %v", skillResults, err)
	}
	if _, err := projection.GetSkill(t.Context(), principal, toolGet("engineering", "review", "1.0.0", digest("4"))); err != nil {
		t.Fatalf("GetSkill() = %v", err)
	}
	mcpResults, err := projection.SearchMCPs(t.Context(), principal, ToolSearchRequest{WorkspaceID: "engineering", Query: "issues"})
	if err != nil || len(mcpResults) != 1 || mcpResults[0].Reference.Kind != KindMCP {
		t.Fatalf("SearchMCPs() = %#v, %v", mcpResults, err)
	}
	if _, err := projection.GetMCP(t.Context(), principal, toolGet("engineering", "issues", "1.0.0", digest("5"))); err != nil {
		t.Fatalf("GetMCP() = %v", err)
	}
}

func newFixture(t *testing.T) (*Service, *flowregistry.Registry, *stageregistry.Memory, *capabilityregistry.Memory) {
	t.Helper()
	flows := flowregistry.NewMemory()
	worknodes := stageregistry.NewMemory()
	workflow, err := flowcatalog.New(flowcatalog.Config{Flows: flows, WorkNodes: worknodes})
	if err != nil {
		t.Fatal(err)
	}
	metadata := capabilityregistry.NewMemory()
	blobs, err := capabilityregistry.NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	capabilities, err := capabilityregistry.New(metadata, blobs)
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(Config{Flows: flows, Workflow: workflow, Capabilities: capabilities})
	if err != nil {
		t.Fatal(err)
	}
	return service, flows, worknodes, metadata
}

func publishFlow(t *testing.T, registry *flowregistry.Registry, workspaceID, name, version, title string) flowregistry.Release {
	t.Helper()
	definition, err := registry.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{
		WorkspaceID:      workspaceID,
		Name:             name,
		SuggestedVersion: version,
		Spec: flowregistry.Spec{
			Title:       title,
			Description: "delivery workflow",
			WorkNodes:   []flowspec.WorkNode{{ID: "execute", Title: "Execute", Kind: flowspec.WorkNodeGenerated, Model: "coding", Prompt: "deliver", Outputs: []string{"result"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	definition, err = registry.Publish(t.Context(), flowregistry.PublishRequest{WorkspaceID: workspaceID, Name: name, Version: version, Notes: title, UpdateLatest: true, ExpectedRevision: definition.Draft.Revision, ExpectedTagRevision: definition.TagRevision})
	if err != nil {
		t.Fatal(err)
	}
	for _, release := range definition.Releases {
		if release.Version == version {
			return release
		}
	}
	t.Fatal("published Flow release missing")
	return flowregistry.Release{}
}

func publishWorkNode(t *testing.T, registry *stageregistry.Memory, workspaceID, name, version, prompt string) stageregistry.Release {
	t.Helper()
	definition, err := registry.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: workspaceID, Name: name, SuggestedVersion: version, Spec: stageregistry.Spec{Title: name, Model: "coding", Skills: []string{}, MCP: []string{}, UnitGate: "test", Timeout: "30 min", Prompt: prompt}})
	if err != nil {
		t.Fatal(err)
	}
	definition, err = registry.Publish(t.Context(), stageregistry.PublishRequest{WorkspaceID: workspaceID, Name: name, Version: version, Notes: prompt, UpdateLatest: true, ExpectedRevision: definition.Draft.Revision, ExpectedTagRev: definition.TagRev})
	if err != nil {
		t.Fatal(err)
	}
	for _, release := range definition.Releases {
		if release.Version == version {
			return release
		}
	}
	t.Fatal("published WorkNode release missing")
	return stageregistry.Release{}
}

func storeCapability(t *testing.T, metadata *capabilityregistry.Memory, value capabilityregistry.Capability) {
	t.Helper()
	value.ID = string(value.Scope) + ":" + value.WorkspaceID + ":" + string(value.Kind) + ":" + value.Name
	if err := metadata.Store(t.Context(), value, capabilityregistry.ExpectedRevisions{}); err != nil {
		t.Fatal(err)
	}
}

func member(workspaceID string) identity.Principal {
	return identity.Principal{SubjectID: "member-" + workspaceID, Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{workspaceID}}
}

func manifest(kind capabilityregistry.Kind, name, version string) capabilityregistry.Manifest {
	return capabilityregistry.Manifest{APIVersion: "fusion.io/v1alpha1", Kind: kind, Name: name, Owner: "test", Version: version, Raw: "name: " + name + "\nversion: " + version}
}

func digest(value string) string { return strings.Repeat(value, 64) }

func findSummary(values []Summary, name string) (Summary, bool) {
	for _, value := range values {
		if value.Reference.Name == name {
			return value, true
		}
	}
	return Summary{}, false
}

func toolGet(workspaceID, name, version, digest string) ToolGetRequest {
	return ToolGetRequest{WorkspaceID: workspaceID, Name: name, Version: version, Digest: digest}
}
