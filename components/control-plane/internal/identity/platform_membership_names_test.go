package identity_test

import (
	"context"
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"reflect"
	"testing"
)

func TestPlatformUsersIncludeCurrentWorkspaceNamesAndRoles(t *testing.T) {
	repo, service := platformMembershipFixture(t)
	ctx := t.Context()
	admin := identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin}
	assertPlatformMemberships(t, service, admin, "Alpha")
	workspace, err := repo.FindWorkspace(ctx, "a")
	if err != nil {
		t.Fatalf("find workspace: %v", err)
	}
	workspace.Name = "Renamed"
	if _, err = repo.SaveWorkspace(ctx, workspace, workspace.Revision); err != nil {
		t.Fatalf("rename workspace: %v", err)
	}
	assertPlatformMemberships(t, service, admin, "Renamed")
	workspaceAdmin := identity.Principal{SubjectID: "member", PlatformRole: identity.PlatformRoleMember, Memberships: []identity.Membership{{WorkspaceID: "a", Role: identity.WorkspaceAdmin}}}
	if _, err = service.ListPlatformUsers(ctx, workspaceAdmin); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("workspace admin list error = %v", err)
	}
}

func platformMembershipFixture(t *testing.T) (*identitytest.MemoryRepository, *identity.Service) {
	t.Helper()
	repo := identitytest.NewMemoryRepository()
	service := identity.NewService(repo)
	ctx := t.Context()
	now := identity.Now(service).UTC()
	if err := repo.CreateOrganization(ctx, identity.Organization{ID: identity.DefaultOrganizationID}); err != nil {
		t.Fatal(err)
	}
	for _, user := range []identity.User{
		{ID: "admin", Email: "admin@example.com", Status: identity.UserActive},
		{ID: "member", Email: "member@example.com", Status: identity.UserActive},
		{ID: "empty", Email: "empty@example.com", Status: identity.UserActive},
	} {
		if err := repo.CreateUser(ctx, user); err != nil {
			t.Fatalf("create user %s: %v", user.ID, err)
		}
	}
	for _, role := range []identity.OrganizationMembership{
		{OrganizationID: identity.DefaultOrganizationID, UserID: "admin", Role: identity.PlatformRoleAdmin},
		{OrganizationID: identity.DefaultOrganizationID, UserID: "member", Role: identity.PlatformRoleMember},
	} {
		if err := repo.UpsertOrganizationMembership(ctx, role); err != nil {
			t.Fatalf("set platform role for %s: %v", role.UserID, err)
		}
	}
	for _, workspace := range []identity.Workspace{
		{ID: "a", OrganizationID: identity.DefaultOrganizationID, Name: "Alpha", Status: "active", Public: true, Revision: 1},
		{ID: "b", OrganizationID: identity.DefaultOrganizationID, Name: "Beta", Status: "archived", Revision: 1},
	} {
		if err := repo.CreateWorkspace(ctx, workspace); err != nil {
			t.Fatalf("create workspace %s: %v", workspace.ID, err)
		}
	}
	for _, membership := range []identity.Membership{
		{UserID: "member", WorkspaceID: "a", OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceAdmin, CreatedAt: now},
		{UserID: "member", WorkspaceID: "b", OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceViewer, CreatedAt: now},
		{UserID: "admin", WorkspaceID: "a", OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceMember, CreatedAt: now},
	} {
		if err := repo.UpsertMembership(ctx, membership); err != nil {
			t.Fatalf("set membership for %s in %s: %v", membership.UserID, membership.WorkspaceID, err)
		}
	}
	return repo, service
}

func assertPlatformMemberships(t *testing.T, service *identity.Service, admin identity.Principal, name string) {
	t.Helper()
	users, err := service.ListPlatformUsers(t.Context(), admin)
	if err != nil {
		t.Fatalf("list platform users: %v", err)
	}
	if len(users) != 3 {
		t.Fatalf("platform users = %#v, want 3 users", users)
	}
	wantAdmin := []identity.PlatformWorkspaceMembership{{WorkspaceID: "a", WorkspaceName: name, WorkspacePublic: true, Role: identity.WorkspaceMember}}
	if users[0].PlatformRole != identity.PlatformRoleAdmin || !reflect.DeepEqual(users[0].WorkspaceMemberships, wantAdmin) {
		t.Fatalf("admin projection = %#v, want memberships %#v", users[0], wantAdmin)
	}
	if users[1].WorkspaceMemberships == nil || len(users[1].WorkspaceMemberships) != 0 {
		t.Fatalf("empty memberships = %#v", users[1].WorkspaceMemberships)
	}
	want := []identity.PlatformWorkspaceMembership{{WorkspaceID: "a", WorkspaceName: name, WorkspacePublic: true, Role: identity.WorkspaceAdmin}, {WorkspaceID: "b", WorkspaceName: "Beta", Role: identity.WorkspaceViewer}}
	if users[2].PlatformRole != identity.PlatformRoleMember || !reflect.DeepEqual(users[2].WorkspaceMemberships, want) {
		t.Fatalf("member projection = %#v, want memberships %#v", users[2], want)
	}
}

type failingPlatformWorkspaceRepository struct {
	identity.Repository
	err error
}

func (r failingPlatformWorkspaceRepository) ListWorkspaces(context.Context, string, bool) ([]identity.Workspace, error) {
	return nil, r.err
}

func TestPlatformUsersPropagateWorkspaceReadError(t *testing.T) {
	want := errors.New("workspace read failure")
	service := identity.NewService(failingPlatformWorkspaceRepository{Repository: identitytest.NewMemoryRepository(), err: want})
	if _, err := service.ListPlatformUsers(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin}); !errors.Is(err, want) {
		t.Fatalf("list error = %v, want %v", err, want)
	}
}
