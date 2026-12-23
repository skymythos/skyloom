package planningasset

import (
	"strings"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
)

func TestPublicWorkflowAssetsKeepSourceMetadataInSearchAndGet(t *testing.T) {
	service, flows, nodes, _ := newFixture(t)
	flow, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "origin", Name: "public-delivery", Scope: flowregistry.ScopePublic, SaveCurrent: true, Spec: flowregistry.Spec{Title: "Public delivery", WorkNodes: []flowspec.WorkNode{{ID: "work", Title: "Work", Kind: flowspec.WorkNodeGenerated, Prompt: "Deliver", Model: "coding", Outputs: []string{"result"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	node, err := nodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "origin", Name: "public-node", Scope: stageregistry.ScopePublic, SaveCurrent: true, Spec: stageregistry.Spec{Title: "Public node", Prompt: "Deliver", Model: "coding", UnitGate: "test", Timeout: "1m"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, reference := range []Reference{{Kind: KindFlow, Name: flow.Name, Version: flow.Tags["latest"], Digest: flow.Releases[0].Digest}, {Kind: KindWorkNode, Name: node.Name, Version: node.Tags["latest"], Digest: node.Releases[0].Digest}} {
		t.Run(string(reference.Kind), func(t *testing.T) {
			results, searchErr := service.Search(t.Context(), member("engineering"), SearchRequest{WorkspaceID: "engineering", Kind: reference.Kind})
			if searchErr != nil {
				t.Fatal(searchErr)
			}
			summary, found := findSummary(results, reference.Name)
			if !found || summary.Scope != ScopePublic || summary.WorkspaceID != "origin" {
				t.Fatalf("source metadata missing from search: %#v", results)
			}
			detail, getErr := service.Get(t.Context(), member("engineering"), GetRequest{WorkspaceID: "engineering", Reference: reference})
			if getErr != nil || detail.Scope != ScopePublic || detail.WorkspaceID != "origin" {
				t.Fatalf("source metadata missing from exact get: %#v %v", detail, getErr)
			}
			if reference.Kind == KindFlow && !strings.Contains(string(detail.Content), `"workspaceId":"origin"`) {
				t.Fatalf("Flow content lost immutable source identity: %s", detail.Content)
			}
		})
	}
}
