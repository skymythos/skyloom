package knowledgehttp

import (
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

func TestKnowledgePrincipalMaintenancePermissions(t *testing.T) {
	base := knowledge.KnowledgeBase{Scope: knowledge.KnowledgeScopeWorkspace, OwnerWorkspaceID: "source", CreatedBy: "author"}
	for _, test := range []struct {
		name      string
		principal iam.Principal
		edit      bool
		delete    bool
		operator  bool
	}{
		{name: "unassigned platform admin", principal: iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}, edit: true, delete: true, operator: true},
		{name: "operations", principal: iam.Principal{SubjectID: "operations", PlatformRole: iam.PlatformRoleOperations, Roles: []iam.Role{iam.RoleSystemAdmin}}, operator: true},
		{name: "author member", principal: iam.Principal{SubjectID: "author", Memberships: []iam.Membership{{WorkspaceID: "source", Role: iam.WorkspaceMember}}}, edit: true, delete: true},
		{name: "other member", principal: iam.Principal{SubjectID: "other", Memberships: []iam.Membership{{WorkspaceID: "source", Role: iam.WorkspaceMember}}}, edit: true},
		{name: "workspace admin", principal: iam.Principal{SubjectID: "other", Memberships: []iam.Membership{{WorkspaceID: "source", Role: iam.WorkspaceAdmin}}}, edit: true, delete: true},
		{name: "author viewer", principal: iam.Principal{SubjectID: "author", Memberships: []iam.Membership{{WorkspaceID: "source", Role: iam.WorkspaceViewer}}}},
		{name: "foreign author", principal: iam.Principal{SubjectID: "author", Memberships: []iam.Membership{{WorkspaceID: "other", Role: iam.WorkspaceAdmin}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			principal := projectKnowledgePrincipal(test.principal)
			if got := principal.CanManageKnowledgeBase(base); got != test.edit {
				t.Fatalf("CanManageKnowledgeBase = %v, want %v", got, test.edit)
			}
			if got := principal.CanDeleteKnowledgeBase(base); got != test.delete {
				t.Fatalf("CanDeleteKnowledgeBase = %v, want %v", got, test.delete)
			}
			if principal.PlatformOperator != test.operator {
				t.Fatalf("PlatformOperator = %v, want %v", principal.PlatformOperator, test.operator)
			}
		})
	}
}
