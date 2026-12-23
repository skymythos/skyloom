package identity_test

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPersonalCredentialAuthorityUsesCurrentMembershipAndAccountState(t *testing.T) {
	f := newDirectoryFixture(t)
	ctx := t.Context()
	if err := f.repository.UpsertOrganizationMembership(ctx, identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: f.member.SubjectID, Role: identity.OrganizationMember}); err != nil {
		t.Fatal(err)
	}
	if err := f.repository.UpsertMembership(ctx, identity.Membership{UserID: f.member.SubjectID, WorkspaceID: f.workspaceID, OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceViewer}); err != nil {
		t.Fatal(err)
	}
	if err := f.service.AuthorizePersonalCredentials(ctx, f.member.SubjectID, f.workspaceID); err != nil {
		t.Fatal(err)
	}
	if err := f.repository.DeleteMembership(ctx, f.member.SubjectID, f.workspaceID); err != nil {
		t.Fatal(err)
	}
	if err := f.service.AuthorizePersonalCredentials(ctx, f.member.SubjectID, f.workspaceID); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal(err)
	}
	if err := f.service.AuthorizePersonalCredentials(ctx, f.member.SubjectID, ""); err != nil {
		t.Fatal(err)
	}
	for _, userID := range []string{"33333333-3333-4333-8333-333333333333", "44444444-4444-4444-8444-444444444444", "missing"} {
		if err := f.service.AuthorizePersonalCredentials(ctx, userID, ""); !errors.Is(err, identity.ErrForbidden) {
			t.Fatalf("user %s: %v", userID, err)
		}
	}
}

func TestWorkspaceCredentialAuthorityRejectsArchivedWorkspace(t *testing.T) {
	f := newDirectoryFixture(t)
	workspace, err := f.repository.FindWorkspace(t.Context(), f.workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	workspace.ID, workspace.Public, workspace.Revision = "private-a", false, 1
	if err := f.repository.CreateWorkspace(t.Context(), workspace); err != nil {
		t.Fatal(err)
	}
	if err := f.service.AuthorizeWorkspaceCredentials(t.Context(), workspace.ID); err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin}
	if _, err := f.service.ArchiveWorkspace(t.Context(), admin, workspace.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.service.AuthorizeWorkspaceCredentials(t.Context(), workspace.ID); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal(err)
	}
	if err := f.service.AuthorizeWorkspaceCredentials(t.Context(), "missing"); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestWorkspaceSettingsPostgresPreservesDescriptionAndRevision(t *testing.T) {
	pool, repository, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	service := identity.NewService(repository)
	user, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "settings@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Team", OrganizationSlug: "team"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := service.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := identity.FindPublicWorkspace(t.Context(), repository, identity.DefaultOrganizationID)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := service.UpdateWorkspaceSettings(t.Context(), principal, identity.UpdateWorkspaceInput{WorkspaceID: workspace.ID, Name: "研发工作区", Description: "团队共有信息", ExpectedRevision: workspace.Revision})
	if err != nil || updated.Description != "团队共有信息" || updated.Revision != workspace.Revision+1 {
		t.Fatalf("update %#v %v", updated, err)
	}
	loaded, err := service.GetWorkspaceSettings(t.Context(), principal, workspace.ID)
	if err != nil || loaded.Name != updated.Name || loaded.Description != updated.Description {
		t.Fatalf("read %#v %v", loaded, err)
	}
	listed, err := repository.ListWorkspaces(t.Context(), identity.DefaultOrganizationID, false)
	if err != nil || len(listed) != 1 || listed[0].Description != updated.Description {
		t.Fatalf("list %#v %v", listed, err)
	}
}
