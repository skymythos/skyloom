package capabilityregistry

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestWorkspaceMembersEditAllCapabilitiesButDeleteOnlyTheirOwn(t *testing.T) {
	for _, kind := range []Kind{KindSkill, KindMCP} {
		t.Run(string(kind), func(t *testing.T) {
			registry := newTestRegistry(t)
			author := identity.Principal{SubjectID: "author", Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceMember}}}
			member := identity.Principal{SubjectID: "editor", WorkspaceIDs: []string{"team"}, Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceMember}}}
			workspaceAdmin := identity.Principal{SubjectID: "workspace-admin", WorkspaceIDs: []string{"team"}, Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceAdmin}}}
			request := newSkillDraft(ScopeWorkspace, "team", "member-tools", "1.0.0", 0)
			if kind == KindMCP {
				request = newMCPDraft(ScopeWorkspace, "team", "member-tools", "1.0.0", 0)
			}
			created, err := registry.SaveDraft(t.Context(), author, request)
			if err != nil {
				t.Fatal(err)
			}
			request.ExpectedRevision = created.Draft.Revision
			edited, err := registry.SaveDraft(t.Context(), member, request)
			if err != nil {
				t.Fatal(err)
			}
			request.ExpectedRevision = edited.Draft.Revision
			adminEdited, err := registry.SaveDraft(t.Context(), workspaceAdmin, request)
			if err != nil {
				t.Fatalf("workspace admin edit = %v", err)
			}
			published, err := registry.Publish(t.Context(), author, PublishRequest{Scope: ScopeWorkspace, WorkspaceID: "team", Kind: kind, Name: "member-tools", Version: "1.0.0", ExpectedRevision: adminEdited.Draft.Revision, UpdateLatest: true})
			if err != nil {
				t.Fatal(err)
			}
			deletion := DeleteRequest{Scope: ScopeWorkspace, WorkspaceID: "team", Kind: kind, Name: "member-tools", ExpectedTagRevision: published.TagRevision}
			outsider := identity.Principal{SubjectID: "outsider", WorkspaceIDs: []string{"other"}}
			if err = registry.Delete(t.Context(), outsider, deletion); !errors.Is(err, ErrForbidden) {
				t.Fatalf("outside workspace delete = %v", err)
			}
			if err = registry.Delete(t.Context(), member, deletion); !errors.Is(err, ErrForbidden) {
				t.Fatalf("other member delete = %v, want forbidden", err)
			}
			if err = registry.Delete(t.Context(), workspaceAdmin, deletion); err != nil {
				t.Fatal(err)
			}
		})
	}
}
