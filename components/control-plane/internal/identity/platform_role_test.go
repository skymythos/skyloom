package identity_test

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"testing"
)

func TestPlatformRolesSeparateOperationsFromTeamGovernance(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		role       identity.PlatformRole
		operates   bool
		governs    bool
		legacyRole identity.Role
	}{
		{role: identity.PlatformRoleAdmin, operates: true, governs: true, legacyRole: identity.RolePlatformAdmin},
		{role: identity.PlatformRoleOperations, operates: true, governs: false, legacyRole: identity.RolePlatformOperations},
		{role: identity.PlatformRoleMember, operates: false, governs: false, legacyRole: identity.RolePlatformMember},
	} {
		principal := identity.Principal{SubjectID: "user-1", PlatformRole: test.role, Roles: []identity.Role{test.legacyRole}}
		if principal.CanOperatePlatform() != test.operates || principal.CanGovernTeam() != test.governs {
			t.Fatalf("role %q operates=%t governs=%t", test.role, principal.CanOperatePlatform(), principal.CanGovernTeam())
		}
	}

	workspaceAdmin := identity.Principal{SubjectID: "workspace-admin", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceAdmin}}}
	if workspaceAdmin.CanOperatePlatform() || workspaceAdmin.CanGovernTeam() {
		t.Fatal("Workspace Admin was elevated to a platform role")
	}
}

func TestSingleOrganizationRejectsASecondOrganization(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := service.ResolveActivePrincipal(t.Context(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateOrganization(t.Context(), principal, identity.CreateOrganizationInput{Slug: "second-org", Name: "Second", FirstAdminID: admin.ID}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("CreateOrganization() error = %v, want ErrConflict", err)
	}
}
