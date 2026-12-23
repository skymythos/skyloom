package identity_test

import (
	"encoding/base64"
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"testing"
)

func TestWorkspaceRoleChangesDoNotElevatePlatformMember(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	_, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	admin, _ := servicePrincipal(t, service, "admin@example.com", "correct horse battery staple")
	workspaceID := mustPublicWorkspaceID(t, repository)
	otherWorkspaceID := createRoleIsolationWorkspace(t, repository, service)
	password := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	created, err := service.CreatePlatformAccount(t.Context(), admin, "member@example.com", "Member", identity.PlatformRoleMember, password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.AddExistingWorkspaceMember(t.Context(), admin, workspaceID, created.User.UserID, identity.WorkspaceMember); err != nil {
		t.Fatal(err)
	}
	login, err := service.Login(t.Context(), created.User.Email, password)
	if err != nil || login.Token == "" {
		t.Fatalf("member login=%#v err=%v", login, err)
	}
	requireWorkspacePlatformMember(t, service, login.Token, workspaceID, otherWorkspaceID, false)
	if err = service.UpdateWorkspaceMember(t.Context(), admin, workspaceID, created.User.UserID, identity.WorkspaceAdmin); err != nil {
		t.Fatal(err)
	}
	workspaceAdmin := requireWorkspacePlatformMember(t, service, login.Token, workspaceID, otherWorkspaceID, true)
	if err = service.SetPlatformRole(t.Context(), workspaceAdmin, created.User.UserID, identity.PlatformRoleAdmin); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("workspace admin SetPlatformRole() error=%v", err)
	}
	if _, err = service.ListWorkspaceAccess(t.Context(), workspaceAdmin, otherWorkspaceID); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("other workspace access error=%v", err)
	}
	if err = service.UpdateWorkspaceMember(t.Context(), workspaceAdmin, workspaceID, created.User.UserID, identity.WorkspaceMember); err != nil {
		t.Fatal(err)
	}
	requireWorkspacePlatformMember(t, service, login.Token, workspaceID, otherWorkspaceID, false)
}

func createRoleIsolationWorkspace(t *testing.T, repository identity.Repository, service *identity.Service) string {
	t.Helper()
	now := identity.Now(service).UTC()
	workspace := identity.Workspace{ID: "22222222-2222-4222-8222-222222222222", OrganizationID: identity.DefaultOrganizationID, Name: "Other Workspace", Status: "active", CreatedAt: now, UpdatedAt: now}
	if err := repository.CreateWorkspace(t.Context(), workspace); err != nil {
		t.Fatal(err)
	}
	return workspace.ID
}

func requireWorkspacePlatformMember(t *testing.T, service *identity.Service, token, workspaceID, otherWorkspaceID string, canManage bool) identity.Principal {
	t.Helper()
	principal, ok := service.Authenticate(t.Context(), token)
	if !ok {
		t.Fatal("member session did not authenticate after workspace role change")
	}
	if principal.PlatformRole != identity.PlatformRoleMember || principal.CanOperatePlatform() || principal.CanGovernTeam() || principal.HasRole(identity.RoleSystemAdmin) {
		t.Fatalf("workspace role changed platform permissions: %#v", principal)
	}
	if principal.CanManageWorkspace(workspaceID) != canManage || principal.CanManageWorkspace(otherWorkspaceID) || principal.CanAccessWorkspace(otherWorkspaceID) {
		t.Fatalf("workspace access does not match role: %#v", principal)
	}
	return principal
}
