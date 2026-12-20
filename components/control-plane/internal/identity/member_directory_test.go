package identity_test

import (
	"context"
	"encoding/json"
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"slices"
	"testing"
)

type directoryFixture struct {
	service     *identity.Service
	repository  *identitytest.MemoryRepository
	workspaceID string
	member      identity.Principal
}

func newDirectoryFixture(t *testing.T) directoryFixture {
	t.Helper()
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	if _, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"}); err != nil {
		t.Fatal(err)
	}
	admin, _ := servicePrincipal(t, service, "admin@example.com", "correct horse battery staple")
	workspaceID := mustPublicWorkspaceID(t, repository)
	if _, err := service.InviteWorkspaceMember(t.Context(), admin, workspaceID, "pending@example.com", identity.WorkspaceMember); err != nil {
		t.Fatal(err)
	}
	now := identity.Now(service).UTC()
	users := []identity.User{
		{ID: "11111111-1111-4111-8111-111111111111", Email: "viewer@example.com", DisplayName: "Viewer", Status: identity.UserActive, Kind: identity.UserKindHuman},
		{ID: "33333333-3333-4333-8333-333333333333", Email: "suspended@example.com", DisplayName: "Suspended", Status: identity.UserSuspended, Kind: identity.UserKindHuman},
		{ID: "44444444-4444-4444-8444-444444444444", Email: "bot@service.invalid", DisplayName: "Bot", Status: identity.UserActive, Kind: identity.UserKindService},
	}
	for _, user := range users {
		user.PasswordHash, user.CreatedAt, user.UpdatedAt = "irrelevant", now, now
		if err := repository.CreateUser(t.Context(), user); err != nil {
			t.Fatal(err)
		}
		if err := repository.UpsertMembership(t.Context(), identity.Membership{UserID: user.ID, WorkspaceID: workspaceID, Role: identity.WorkspaceViewer, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	member := identity.Principal{SubjectID: users[0].ID, Memberships: []identity.Membership{{UserID: users[0].ID, WorkspaceID: workspaceID, Role: identity.WorkspaceViewer}}}
	return directoryFixture{service: service, repository: repository, workspaceID: workspaceID, member: member}
}

func TestWorkspaceMemberDirectoryListsActiveMembersForAnyMember(t *testing.T) {
	fixture := newDirectoryFixture(t)
	directory, err := fixture.service.ListWorkspaceMemberDirectory(t.Context(), fixture.member, fixture.workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(directory))
	for _, member := range directory {
		names = append(names, member.DisplayName+"/"+string(member.Kind)+"/"+string(member.Status))
	}
	slices.Sort(names)
	if want := []string{"Admin/human/active", "Viewer/human/active"}; !slices.Equal(names, want) {
		t.Fatalf("directory=%v want %v", names, want)
	}
}

func TestWorkspaceMemberDirectoryDoesNotDiscloseEmailRoleOrInvitations(t *testing.T) {
	fixture := newDirectoryFixture(t)
	directory, err := fixture.service.ListWorkspaceMemberDirectory(t.Context(), fixture.member, fixture.workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(directory)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		keys := make([]string, 0, len(row))
		for key := range row {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		if want := []string{"displayName", "kind", "status", "userId"}; !slices.Equal(keys, want) {
			t.Fatalf("fields=%v want %v", keys, want)
		}
	}
}

func TestWorkspaceMemberDirectoryAuthorization(t *testing.T) {
	fixture := newDirectoryFixture(t)
	other := "99999999-9999-4999-8999-999999999999"
	cases := map[string]struct {
		principal   identity.Principal
		workspaceID string
		allowed     bool
	}{
		"non-member":          {principal: identity.Principal{SubjectID: other, Memberships: []identity.Membership{{UserID: other, WorkspaceID: "other-workspace", Role: identity.WorkspaceAdmin}}}, workspaceID: fixture.workspaceID},
		"anonymous":           {principal: identity.Principal{Memberships: fixture.member.Memberships}, workspaceID: fixture.workspaceID},
		"empty workspace":     {principal: fixture.member},
		"assigned workspace":  {principal: identity.Principal{SubjectID: other, WorkspaceIDs: []string{fixture.workspaceID}}, workspaceID: fixture.workspaceID, allowed: true},
		"platform operations": {principal: identity.Principal{SubjectID: other, PlatformRole: identity.PlatformRoleOperations}, workspaceID: fixture.workspaceID, allowed: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := fixture.service.ListWorkspaceMemberDirectory(t.Context(), tc.principal, tc.workspaceID)
			if tc.allowed != (err == nil) || !tc.allowed && !errors.Is(err, identity.ErrForbidden) {
				t.Fatalf("allowed=%v err=%v", tc.allowed, err)
			}
		})
	}
}

type failingMemberRepository struct{ identity.Repository }

func (failingMemberRepository) ListWorkspaceMembers(context.Context, string) ([]identity.WorkspaceMemberView, error) {
	return nil, errors.New("database unavailable")
}

func TestWorkspaceMemberDirectoryReturnsRepositoryErrorAndDefaultsKind(t *testing.T) {
	fixture := newDirectoryFixture(t)
	failing := identity.NewService(failingMemberRepository{Repository: fixture.repository})
	if _, err := failing.ListWorkspaceMemberDirectory(t.Context(), fixture.member, fixture.workspaceID); err == nil {
		t.Fatal("expected repository error")
	}
	legacy := identity.NewService(legacyKindRepository{Repository: fixture.repository})
	directory, err := legacy.ListWorkspaceMemberDirectory(t.Context(), fixture.member, fixture.workspaceID)
	if err != nil || len(directory) != 1 || directory[0].Kind != identity.UserKindHuman {
		t.Fatalf("directory=%#v err=%v", directory, err)
	}
}

type legacyKindRepository struct{ identity.Repository }

func (legacyKindRepository) ListWorkspaceMembers(context.Context, string) ([]identity.WorkspaceMemberView, error) {
	return []identity.WorkspaceMemberView{{UserID: "legacy", DisplayName: "Legacy", Status: identity.UserActive}}, nil
}
