package identity_test

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"testing"
	"time"
)

func bootstrapAdmin(t *testing.T) (*identitytest.MemoryRepository, *identity.Service, identity.User, string) {
	t.Helper()
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	return repository, service, admin, mustPublicWorkspaceID(t, repository)
}

// seedServiceUser stores a service user the way the retired Agent Cowork
// assistant did: a non-login user enrolled as an ordinary Workspace member.
func seedServiceUser(t *testing.T, repository identity.Repository, workspaceID, displayName string) identity.User {
	t.Helper()
	id, err := identity.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	user := identity.User{ID: id, Email: "service+" + id + "@service.invalid", DisplayName: displayName, Status: identity.UserActive, Kind: identity.UserKindService, CreatedAt: now, UpdatedAt: now}
	err = repository.WithTx(t.Context(), func(repo identity.Repository) error {
		workspace, findErr := repo.FindWorkspace(t.Context(), workspaceID)
		if findErr != nil {
			return findErr
		}
		if createErr := repo.CreateUser(t.Context(), user); createErr != nil {
			return createErr
		}
		if membershipErr := repo.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: workspace.OrganizationID, UserID: user.ID, Role: identity.OrganizationMember, CreatedAt: now}); membershipErr != nil {
			return membershipErr
		}
		return repo.UpsertMembership(t.Context(), identity.Membership{UserID: user.ID, WorkspaceID: workspace.ID, OrganizationID: workspace.OrganizationID, Role: identity.WorkspaceMember, CreatedAt: now})
	})
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestServiceUserIsResolvableButCannotAuthenticate(t *testing.T) {
	repository, service, admin, workspaceID := bootstrapAdmin(t)
	user := seedServiceUser(t, repository, workspaceID, "客服助手")
	stored, err := repository.FindUserByID(t.Context(), user.ID)
	if err != nil || stored.Kind != identity.UserKindService {
		t.Fatalf("stored=%#v err=%v", stored, err)
	}
	principal, err := service.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil || !principal.IsService() || !principal.CanAccessWorkspace(workspaceID) || principal.CanGovernTeam() || principal.CanManageWorkspace(workspaceID) {
		t.Fatalf("principal=%#v err=%v", principal, err)
	}
	memberships, _ := repository.ListMemberships(t.Context(), user.ID)
	if len(memberships) != 1 || memberships[0].Role != identity.WorkspaceMember {
		t.Fatalf("memberships=%#v", memberships)
	}

	// No password can ever match an empty hash, and the kind gate refuses first.
	if _, err = service.Login(t.Context(), user.Email, ""); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("password login error=%v", err)
	}
	if _, err = service.VerifyPasswordForDataPlane(t.Context(), user.Email, ""); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("data plane login error=%v", err)
	}
	// A session forged for the service user must not authenticate.
	if _, err = identity.IssueSession(t.Context(), service, repository, user.ID); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("issueSession error=%v", err)
	}
	// An identity link pointing at the service user must never log in or
	// resolve as a background principal.
	link := identity.IdentityLink{ConnectionID: "conn", Provider: "lark", ExternalTenantID: "tenant", Issuer: "tenant", Subject: "bot", UserID: user.ID}
	if err = repository.CreateIdentityLink(t.Context(), link); err != nil {
		t.Fatal(err)
	}
	external := identity.ExternalIdentity{ConnectionID: "conn", Provider: "lark", ExternalTenantID: "tenant", Issuer: "tenant", Subject: "bot", Email: "x@example.com", DisplayName: "Bot"}
	if _, err = service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{AutoProvision: true}); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("external login error=%v", err)
	}
	if _, err = service.ResolveLinkedPrincipal(t.Context(), identity.ExternalIdentityReference{OrganizationID: identity.DefaultOrganizationID, ConnectionID: "conn", Provider: "lark", ExternalTenantID: "tenant", Issuer: "tenant", Subject: "bot"}); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("linked principal error=%v", err)
	}
	// Service users cannot be promoted to platform operators.
	adminPrincipal, _ := service.ResolveActivePrincipal(t.Context(), admin.ID)
	if err = service.SetPlatformRole(t.Context(), adminPrincipal, user.ID, identity.PlatformRoleAdmin); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("platform role error=%v", err)
	}
	snapshot, err := service.DataPlaneIdentitySnapshot(t.Context())
	if err != nil || len(snapshot.Users) != 1 || snapshot.Users[0].Subject != admin.ID {
		t.Fatalf("snapshot=%#v err=%v", snapshot, err)
	}
}

// TestServiceUsersStayOutOfHumanMemberLists keeps machine identities out of
// people management while ordinary member mutators still reject them.
func TestServiceUsersStayOutOfHumanMemberLists(t *testing.T) {
	repository, service, admin, workspaceID := bootstrapAdmin(t)
	adminPrincipal, _ := service.ResolveActivePrincipal(t.Context(), admin.ID)
	serviceUser := seedServiceUser(t, repository, workspaceID, "bot")
	access, err := service.ListWorkspaceAccess(t.Context(), adminPrincipal, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]identity.UserKind{}
	for _, member := range access.Members {
		kinds[member.UserID] = member.Kind
	}
	if kinds[admin.ID] != identity.UserKindHuman || len(kinds) != 1 {
		t.Fatalf("member kinds=%#v", kinds)
	}
	platformUsers, err := service.ListPlatformUsers(t.Context(), adminPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	kinds = map[string]identity.UserKind{}
	for _, user := range platformUsers {
		kinds[user.UserID] = user.Kind
	}
	if kinds[admin.ID] != identity.UserKindHuman || len(kinds) != 1 {
		t.Fatalf("platform user kinds=%#v", kinds)
	}
	cases := map[string]error{
		"set status":      service.SetUserStatus(t.Context(), adminPrincipal, serviceUser.ID, identity.UserSuspended),
		"set role member": service.SetPlatformRole(t.Context(), adminPrincipal, serviceUser.ID, identity.PlatformRoleMember),
		"set role admin":  service.SetPlatformRole(t.Context(), adminPrincipal, serviceUser.ID, identity.PlatformRoleAdmin),
	}
	for name, got := range map[string]error{
		"update member": service.UpdateWorkspaceMember(t.Context(), adminPrincipal, workspaceID, serviceUser.ID, identity.WorkspaceAdmin),
		"remove member": service.RemoveWorkspaceMember(t.Context(), adminPrincipal, workspaceID, serviceUser.ID),
	} {
		if !errors.Is(got, identity.ErrNotFound) {
			t.Fatalf("%s error=%v", name, got)
		}
	}
	for name, got := range cases {
		if !errors.Is(got, identity.ErrInvalid) || !errors.Is(got, identity.ErrServiceUserManagedByAgentCowork) {
			t.Fatalf("%s error=%v", name, got)
		}
	}
	// Nothing changed: still an active workspace_member with Member platform role.
	principal, err := service.ResolveActivePrincipal(t.Context(), serviceUser.ID)
	if err != nil || principal.Status != identity.UserActive || principal.CanOperatePlatform() || principal.CanManageWorkspace(workspaceID) || !principal.CanAccessWorkspace(workspaceID) {
		t.Fatalf("principal=%#v err=%v", principal, err)
	}
}
