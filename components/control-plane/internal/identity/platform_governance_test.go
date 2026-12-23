package identity_test

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"testing"
)

func TestPlatformRoleDowngradeAndDisableTakeEffectOnExistingSession(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	adminPrincipal, err := service.ResolveActivePrincipal(t.Context(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	publicWorkspaceID := mustPublicWorkspaceID(t, repository)
	hash, err := identity.HashPassword("member password long enough")
	if err != nil {
		t.Fatal(err)
	}
	now := identity.Now(service).UTC()
	member := identity.User{ID: "00000000-0000-4000-8000-000000000099", Email: "member@example.com", DisplayName: "Member", Status: identity.UserActive, PasswordHash: hash, CreatedAt: now, UpdatedAt: now}
	if err = repository.CreateUser(t.Context(), member); err != nil {
		t.Fatal(err)
	}
	if err = repository.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: member.ID, Role: identity.PlatformRoleOperations, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err = repository.UpsertMembership(t.Context(), identity.Membership{UserID: member.ID, WorkspaceID: publicWorkspaceID, OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceMember, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	login, err := service.Login(t.Context(), member.Email, "member password long enough")
	if err != nil {
		t.Fatal(err)
	}
	operations, ok := service.Authenticate(t.Context(), login.Token)
	if !ok || !operations.CanOperatePlatform() || operations.CanGovernTeam() {
		t.Fatalf("operations principal=%#v ok=%t", operations, ok)
	}
	if err = service.SetPlatformRole(t.Context(), operations, admin.ID, identity.PlatformRoleMember); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("Operations SetPlatformRole() error=%v", err)
	}

	if err = service.SetPlatformRole(t.Context(), adminPrincipal, member.ID, identity.PlatformRoleMember); err != nil {
		t.Fatal(err)
	}
	downgraded, ok := service.Authenticate(t.Context(), login.Token)
	if !ok || downgraded.CanOperatePlatform() || downgraded.PlatformRole != identity.PlatformRoleMember {
		t.Fatalf("downgraded principal=%#v ok=%t", downgraded, ok)
	}
	if err = service.SetUserStatus(t.Context(), adminPrincipal, member.ID, identity.UserSuspended); err != nil {
		t.Fatal(err)
	}
	if _, ok = service.Authenticate(t.Context(), login.Token); ok {
		t.Fatal("existing session survived user suspension")
	}
}
