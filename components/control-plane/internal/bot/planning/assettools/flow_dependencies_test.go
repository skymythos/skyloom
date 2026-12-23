package planningasset

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestGetFlowProjectsExactTemplateAndCapabilityDependencies(t *testing.T) {
	t.Parallel()
	service, flows, worknodes, capabilities := newFixture(t)
	template := publishDependencyWorkNode(t, worknodes, "engineering", "delivery-node", "1.0.0", []string{"review@1.0.0"}, []string{"issues"})
	storeCapability(t, capabilities, capabilityregistry.Capability{
		Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindSkill, Name: "review", DisplayName: "Review",
		Releases: []capabilityregistry.Release{
			{Version: "1.0.0", SHA256: digest("a"), ManifestSHA: digest("b"), Manifest: manifest(capabilityregistry.KindSkill, "review", "1.0.0")},
			{Version: "2.0.0", SHA256: digest("c"), ManifestSHA: digest("d"), Manifest: manifest(capabilityregistry.KindSkill, "review", "2.0.0")},
		}, Tags: map[string]string{"latest": "2.0.0"},
	})
	storeCapability(t, capabilities, capabilityregistry.Capability{
		Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindMCP, Name: "issues", DisplayName: "Issues",
		Releases: []capabilityregistry.Release{{Version: "3.0.0", SHA256: digest("e"), ManifestSHA: digest("f"), Manifest: manifest(capabilityregistry.KindMCP, "issues", "3.0.0")}}, Tags: map[string]string{"latest": "3.0.0"},
	})
	flow := publishFlowWithWorkNodes(t, flows, "engineering", "delivery", "1.0.0", []flowspec.WorkNode{{ID: "deliver", Title: "Deliver", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: "delivery-node", Version: template.Version, Digest: template.Digest}, Outputs: []string{"result"}}})

	detail, err := service.Get(t.Context(), member("engineering"), GetRequest{WorkspaceID: "engineering", Reference: Reference{Kind: KindFlow, Name: "delivery", Version: flow.Version, Digest: flow.Digest}})
	if err != nil {
		t.Fatal(err)
	}
	var content flowContent
	if err := json.Unmarshal(detail.Content, &content); err != nil {
		t.Fatal(err)
	}
	want := []flowplanner.PlanningAssetReference{
		{Kind: flowplanner.PlanningAssetMCP, Name: "issues", Version: "3.0.0", Digest: digest("e")},
		{Kind: flowplanner.PlanningAssetSkill, Name: "review", Version: "1.0.0", Digest: digest("a")},
		{Kind: flowplanner.PlanningAssetWorkNode, Name: "delivery-node", Version: template.Version, Digest: template.Digest},
	}
	if len(content.Assets) != len(want) {
		t.Fatalf("assets = %#v, want %#v", content.Assets, want)
	}
	for index := range want {
		if content.Assets[index] != want[index] {
			t.Fatalf("assets = %#v, want %#v", content.Assets, want)
		}
	}
	if len(content.WorkNodes) != 1 || content.WorkNodes[0].Template == nil || content.WorkNodes[0].Template.Version != template.Version || content.WorkNodes[0].Template.Digest != template.Digest {
		t.Fatalf("worknodes changed during dependency projection: %#v", content.WorkNodes)
	}
}

func TestGetFlowFailsClosedWhenCapabilityCannotBeAuthorized(t *testing.T) {
	t.Parallel()
	service, flows, worknodes, _ := newFixture(t)
	template := publishDependencyWorkNode(t, worknodes, "engineering", "delivery-node", "1.0.0", []string{"review@1.0.0"}, nil)
	flow := publishFlowWithWorkNodes(t, flows, "engineering", "delivery", "1.0.0", []flowspec.WorkNode{{ID: "deliver", Title: "Deliver", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: "delivery-node", Version: template.Version, Digest: template.Digest}, Outputs: []string{"result"}}})
	service.capabilities = denyingCapabilityRegistry{}

	_, err := service.Get(t.Context(), member("engineering"), GetRequest{WorkspaceID: "engineering", Reference: Reference{Kind: KindFlow, Name: "delivery", Version: flow.Version, Digest: flow.Digest}})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("Get() error = %v, want ErrForbidden", err)
	}
}

func TestGetFlowWithoutDependenciesKeepsLegacyContentShape(t *testing.T) {
	t.Parallel()
	service, flows, _, _ := newFixture(t)
	flow := publishFlow(t, flows, "engineering", "delivery", "1.0.0", "Delivery")

	detail, err := service.Get(t.Context(), member("engineering"), GetRequest{WorkspaceID: "engineering", Reference: Reference{Kind: KindFlow, Name: "delivery", Version: flow.Version, Digest: flow.Digest}})
	if err != nil {
		t.Fatal(err)
	}
	var content map[string]json.RawMessage
	if err := json.Unmarshal(detail.Content, &content); err != nil {
		t.Fatal(err)
	}
	if _, found := content["assets"]; found {
		t.Fatalf("legacy Flow content unexpectedly contains assets: %s", detail.Content)
	}
	if _, found := content["worknodes"]; !found {
		t.Fatalf("legacy Flow content lost worknodes: %s", detail.Content)
	}
}

type denyingCapabilityRegistry struct{}

func (denyingCapabilityRegistry) List(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
	return nil, capabilityregistry.ErrForbidden
}

func (denyingCapabilityRegistry) Resolve(context.Context, identity.Principal, capabilityregistry.ResolveRequest) (capabilityregistry.ResolveResult, error) {
	return capabilityregistry.ResolveResult{}, capabilityregistry.ErrForbidden
}

func publishDependencyWorkNode(t *testing.T, registry *stageregistry.Memory, workspaceID, name, version string, skills, mcps []string) stageregistry.Release {
	t.Helper()
	definition, err := registry.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: workspaceID, Name: name, SuggestedVersion: version, Spec: stageregistry.Spec{Title: name, Model: "coding", Skills: skills, MCP: mcps, UnitGate: "test", Timeout: "30 min", Prompt: "deliver"}})
	if err != nil {
		t.Fatal(err)
	}
	definition, err = registry.Publish(t.Context(), stageregistry.PublishRequest{WorkspaceID: workspaceID, Name: name, Version: version, Notes: "deliver", UpdateLatest: true, ExpectedRevision: definition.Draft.Revision, ExpectedTagRev: definition.TagRev})
	if err != nil {
		t.Fatal(err)
	}
	return definition.Releases[0]
}

func publishFlowWithWorkNodes(t *testing.T, registry *flowregistry.Registry, workspaceID, name, version string, worknodes []flowspec.WorkNode) flowregistry.Release {
	t.Helper()
	definition, err := registry.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: workspaceID, Name: name, SuggestedVersion: version, Spec: flowregistry.Spec{Title: name, WorkNodes: worknodes}})
	if err != nil {
		t.Fatal(err)
	}
	definition, err = registry.Publish(t.Context(), flowregistry.PublishRequest{WorkspaceID: workspaceID, Name: name, Version: version, Notes: name, UpdateLatest: true, ExpectedRevision: definition.Draft.Revision, ExpectedTagRevision: definition.TagRevision})
	if err != nil {
		t.Fatal(err)
	}
	return definition.Releases[0]
}
