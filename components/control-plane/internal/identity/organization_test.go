package identity_test

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"testing"
)

func TestInstallationKeepsOneOrganization(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: admin.ID, Roles: []identity.Role{identity.RoleSystemAdmin}}
	if _, err = service.CreateOrganization(t.Context(), principal, identity.CreateOrganizationInput{Slug: "acme-cn", Name: "Acme China", FirstAdminID: admin.ID}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("second Organization error=%v", err)
	}
	memberCount, err := service.CountOrganizationMembers(t.Context(), principal, identity.DefaultOrganizationID)
	if err != nil || memberCount != 1 {
		t.Fatalf("member count=%d err=%v", memberCount, err)
	}
	workspace, err := repository.FindWorkspace(t.Context(), mustPublicWorkspaceID(t, repository))
	if err = service.CanUseWorkspaceOrganization(t.Context(), workspace.ID); err != nil {
		t.Fatalf("active workspace rejected: %v", err)
	}
	memberships, err := repository.ListOrganizationMemberships(t.Context(), admin.ID)
	if err != nil || len(memberships) != 1 || memberships[0].Role != identity.PlatformRoleAdmin {
		t.Fatalf("memberships=%#v err=%v", memberships, err)
	}
	if _, err = service.ArchiveOrganization(t.Context(), principal, identity.DefaultOrganizationID, 1); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("default archive error=%v", err)
	}
}

func TestOrganizationAdminCannotCreateOrganization(t *testing.T) {
	service := identity.NewService(identitytest.NewMemoryRepository())
	_, err := service.CreateOrganization(t.Context(), identity.Principal{SubjectID: "org-admin", OrganizationMemberships: []identity.OrganizationMembership{{OrganizationID: "org-1", Role: identity.OrganizationAdmin}}}, identity.CreateOrganizationInput{Slug: "other-org", Name: "Other", FirstAdminID: "org-admin"})
	if !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("error=%v", err)
	}
}

func TestOrganizationMemberCountRequiresOrganizationAdministration(t *testing.T) {
	service := identity.NewService(identitytest.NewMemoryRepository())
	if _, err := service.CountOrganizationMembers(t.Context(), identity.Principal{SubjectID: "member-1"}, identity.DefaultOrganizationID); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("error=%v", err)
	}
}
