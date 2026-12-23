package flowdesign

import (
	"errors"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestInternalDesignActorAuditAndExtraction(t *testing.T) {
	flows, nodes := flowregistry.NewMemory(), stageregistry.NewMemory()
	created, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "source", Spec: flowregistry.Spec{Title: "Source", WorkNodes: []flowspec.WorkNode{{ID: "work", Title: "Work", Kind: flowspec.WorkNodeGenerated, Prompt: "Work", Model: "task-default", Outputs: []string{"result"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	tools := NewAgentBotTools(New(flows, nodes))
	title := "Internal edit"
	updated, err := tools.ApplyChanges(t.Context(), "trusted-employee", ApplyChangesRequest{WorkspaceID: "workspace-a", Name: "source", BaseRevision: created.Draft.Revision, IdempotencyKey: "internal-edit", Operations: []Operation{{Op: "flow.setMetadata", Title: &title}}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Definition.CreatedBy != "" || updated.Definition.CreatedAt != created.CreatedAt || updated.Definition.UpdatedBy != "trusted-employee" {
		t.Fatalf("internal edit claimed creator: %#v", updated.Definition)
	}
	extracted, err := tools.ExtractWorkNode(t.Context(), "trusted-employee", ExtractRequest{WorkspaceID: "workspace-a", FlowName: "source", BaseRevision: updated.Revision, NodeID: "work", WorkNodeName: "extracted", IdempotencyKey: "internal-extract"})
	if err != nil {
		t.Fatal(err)
	}
	definitions, err := nodes.List(t.Context(), "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range definitions {
		if definition.Name == "extracted" && (definition.CreatedBy != "trusted-employee" || definition.UpdatedBy != "trusted-employee" || definition.CreatedAt == "") {
			t.Fatalf("extraction audit: %#v (%#v)", definition, extracted)
		}
	}
}

func TestInternalDesignPreservesCallerPrincipalAndViewerRestriction(t *testing.T) {
	flows := flowregistry.NewMemory()
	creator := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "creator", Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember}}})
	seed, err := flows.SaveDraft(creator, flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "source", Spec: flowregistry.Spec{Title: "Source"}})
	if err != nil {
		t.Fatal(err)
	}
	service := New(flows, stageregistry.NewMemory())
	viewer := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "viewer", Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceViewer}}})
	title := "Denied"
	request := ApplyChangesRequest{WorkspaceID: "workspace-a", Name: "source", BaseRevision: seed.Draft.Revision, IdempotencyKey: "viewer-edit", Operations: []Operation{{Op: "flow.setMetadata", Title: &title}}}
	if _, err = service.ApplyChanges(viewer, Actor{ID: "trusted-tool", Kind: ActorAgentBot}, request); !errors.Is(err, flowregistry.ErrForbidden) {
		t.Fatalf("viewer gained actor permission: %v", err)
	}
	request.IdempotencyKey = "member-edit"
	updated, err := service.ApplyChanges(creator, Actor{ID: "trusted-tool", Kind: ActorAgentBot}, request)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Definition.UpdatedBy != "creator" {
		t.Fatalf("principal replaced by actor: %#v", updated.Definition)
	}
}
