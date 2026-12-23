package platformconfighttp

import (
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

func TestKnowledgePrincipalPreservesResourcePermissions(t *testing.T) {
	base := knowledge.KnowledgeBase{Scope: knowledge.KnowledgeScopeWorkspace, OwnerWorkspaceID: "source", CreatedBy: "author"}
	for _, test := range []struct {
		name      string
		principal iam.Principal
		edit      bool
		delete    bool
		admin     bool
		operator  bool
	}{
		{name: "viewer author", principal: iam.Principal{SubjectID: "author", WorkspaceIDs: []string{"source"}, Memberships: []iam.Membership{{WorkspaceID: "source", OrganizationID: "org", Role: iam.WorkspaceViewer}}}},
		{name: "shared member", principal: iam.Principal{SubjectID: "editor", Memberships: []iam.Membership{{WorkspaceID: "source", OrganizationID: "org", Role: iam.WorkspaceMember}}}, edit: true},
		{name: "workspace admin", principal: iam.Principal{SubjectID: "admin", Memberships: []iam.Membership{{WorkspaceID: "source", Role: iam.WorkspaceAdmin}}}, edit: true, delete: true},
		{name: "platform admin", principal: iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}, edit: true, delete: true, admin: true, operator: true},
		{name: "operations", principal: iam.Principal{SubjectID: "operations", PlatformRole: iam.PlatformRoleOperations, Roles: []iam.Role{iam.RoleSystemAdmin}}, operator: true},
		{name: "foreign author", principal: iam.Principal{SubjectID: "author", Memberships: []iam.Membership{{WorkspaceID: "other", Role: iam.WorkspaceAdmin}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			projected := knowledgePrincipal(test.principal)
			if projected.CanManageKnowledgeBase(base) != test.edit || projected.CanDeleteKnowledgeBase(base) != test.delete {
				t.Fatalf("resource authority changed during projection: %+v", projected)
			}
			if projected.SystemAdmin != test.admin || projected.PlatformOperator != test.operator {
				t.Fatalf("platform resource and operational roles conflated: %+v", projected)
			}
		})
	}
}
