package knowledgesync

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

func TestTaskKnowledgePrincipalPreservesResourcePermissions(t *testing.T) {
	t.Parallel()
	base := knowledge.KnowledgeBase{Scope: knowledge.KnowledgeScopeWorkspace, OwnerWorkspaceID: "source", CreatedBy: "author"}
	for _, test := range []struct {
		name      string
		principal identity.Principal
		edit      bool
		delete    bool
		admin     bool
	}{
		{name: "viewer author", principal: identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"source"}, Memberships: []identity.Membership{{WorkspaceID: "source", OrganizationID: "org", Role: identity.WorkspaceViewer}}}},
		{name: "shared member", principal: identity.Principal{SubjectID: "editor", Memberships: []identity.Membership{{WorkspaceID: "source", OrganizationID: "org", Role: identity.WorkspaceMember}}}, edit: true},
		{name: "workspace admin", principal: identity.Principal{SubjectID: "admin", Memberships: []identity.Membership{{WorkspaceID: "source", Role: identity.WorkspaceAdmin}}}, edit: true, delete: true},
		{name: "platform admin", principal: identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin}, edit: true, delete: true, admin: true},
		{name: "operations", principal: identity.Principal{SubjectID: "operations", PlatformRole: identity.PlatformRoleOperations, Roles: []identity.Role{identity.RoleSystemAdmin}}},
		{name: "foreign author", principal: identity.Principal{SubjectID: "author", Memberships: []identity.Membership{{WorkspaceID: "other", Role: identity.WorkspaceAdmin}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			projected := TaskPrincipal(test.principal)
			if projected.CanManageKnowledgeBase(base) != test.edit || projected.CanDeleteKnowledgeBase(base) != test.delete || projected.SystemAdmin != test.admin {
				t.Fatalf("task resource authority changed during projection: %+v", projected)
			}
		})
	}
}
