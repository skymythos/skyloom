package identity_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"strings"
	"testing"
)

func TestPlatformAccountAndExistingWorkspaceMembershipRemainIndependent(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	_, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	admin, _ := servicePrincipal(t, service, "admin@example.com", "correct horse battery staple")
	initialPassword := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	workspaceID := mustPublicWorkspaceID(t, repository)
	created, err := service.CreatePlatformAccount(t.Context(), admin, " NEW@example.com ", " New Member ", identity.PlatformRoleMember, initialPassword)
	if err != nil || created.User.Email != "new@example.com" {
		t.Fatalf("created=%#v err=%v", created.User, err)
	}
	access, err := service.ListWorkspaceAccess(t.Context(), admin, workspaceID)
	if err != nil || len(access.Members) != 1 {
		t.Fatalf("initial access=%#v err=%v", access, err)
	}
	member, err := service.AddExistingWorkspaceMember(t.Context(), admin, workspaceID, created.User.UserID, identity.WorkspaceViewer)
	if err != nil || member.Role != identity.WorkspaceViewer {
		t.Fatalf("member=%#v err=%v", member, err)
	}
	if _, err := service.AddExistingWorkspaceMember(t.Context(), admin, workspaceID, created.User.UserID, identity.WorkspaceAdmin); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("duplicate add error=%v", err)
	}
	login, err := service.Login(t.Context(), "new@example.com", initialPassword)
	if err != nil || login.Token == "" {
		t.Fatalf("login=%#v err=%v", login, err)
	}
	if _, err := service.CreatePlatformAccount(t.Context(), admin, "new@example.com", "duplicate", identity.PlatformRoleAdmin, initialPassword); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("duplicate account error=%v", err)
	}
	viewer := identity.Principal{SubjectID: created.User.UserID, Memberships: []identity.Membership{{UserID: created.User.UserID, WorkspaceID: workspaceID, Role: identity.WorkspaceViewer}}}
	if _, err := service.CreatePlatformAccount(t.Context(), viewer, "other@example.com", "Other", identity.PlatformRoleMember, initialPassword); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("viewer create error=%v", err)
	}
	if _, err := service.ListWorkspaceCandidates(t.Context(), viewer, workspaceID); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("viewer candidates error=%v", err)
	}
	if _, err := service.CreatePlatformAccount(t.Context(), admin, "weak@example.com", "Weak", identity.PlatformRoleMember, "weak-password"); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("weak password error=%v", err)
	}
}

func TestWorkspaceAdminCannotEnumerateOrAddAccountOutsideOrganization(t *testing.T) {
	repo := identitytest.NewMemoryRepository()
	service := identity.NewService(repo)
	_, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	admin, _ := servicePrincipal(t, service, "admin@example.com", "correct horse battery staple")
	workspaceID := mustPublicWorkspaceID(t, repo)
	password := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	created, err := service.CreatePlatformAccount(t.Context(), admin, "manager@example.com", "Manager", identity.PlatformRoleMember, password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AddExistingWorkspaceMember(t.Context(), admin, workspaceID, created.User.UserID, identity.WorkspaceAdmin); err != nil {
		t.Fatal(err)
	}
	manager, _ := servicePrincipal(t, service, "manager@example.com", password)
	outsider := identity.User{ID: "22222222-2222-4222-8222-222222222222", Email: "outside@example.com", DisplayName: "Outside", Status: identity.UserActive, PasswordHash: "irrelevant", CreatedAt: identity.Now(service).UTC(), UpdatedAt: identity.Now(service).UTC()}
	if err := repo.CreateUser(t.Context(), outsider); err != nil {
		t.Fatal(err)
	}
	candidates, err := service.ListWorkspaceCandidates(t.Context(), manager, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range candidates {
		if candidate.UserID == outsider.ID {
			t.Fatalf("cross-organization candidate disclosed: %#v", candidate)
		}
	}
	if _, err := service.AddExistingWorkspaceMember(t.Context(), manager, workspaceID, outsider.ID, identity.WorkspaceMember); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("cross-organization add error=%v", err)
	}
	if _, err := service.AddExistingWorkspaceMember(t.Context(), admin, workspaceID, outsider.ID, identity.WorkspaceMember); err != nil {
		t.Fatalf("platform admin add error=%v", err)
	}
}

func TestPlatformAccountCreationRechecksActorRoleInTransaction(t *testing.T) {
	repo := identitytest.NewMemoryRepository()
	service := identity.NewService(repo)
	_, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	admin, _ := servicePrincipal(t, service, "admin@example.com", "correct horse battery staple")
	password := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	created, err := service.CreatePlatformAccount(t.Context(), admin, "second@example.com", "Second", identity.PlatformRoleAdmin, password)
	if err != nil {
		t.Fatal(err)
	}
	staleAdmin, _ := servicePrincipal(t, service, "second@example.com", password)
	if err := service.SetPlatformRole(t.Context(), admin, created.User.UserID, identity.PlatformRoleMember); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreatePlatformAccount(t.Context(), staleAdmin, "third@example.com", "Third", identity.PlatformRoleAdmin, password); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("stale admin create error=%v", err)
	}
}

func TestWorkspaceInvitationLifecycle(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Platform Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	principal, ok := servicePrincipal(t, service, "admin@example.com", "correct horse battery staple")
	if !ok || principal.SubjectID != admin.ID {
		t.Fatal("bootstrap administrator could not authenticate")
	}
	publicWorkspaceID := mustPublicWorkspaceID(t, repository)

	first, err := service.InviteWorkspaceMember(t.Context(), principal, publicWorkspaceID, "member@example.com", identity.WorkspaceMember)
	if err != nil || first.Token == "" {
		t.Fatalf("invite result=%#v err=%v", first, err)
	}
	preview, err := service.PreviewInvitation(t.Context(), first.Token)
	if err != nil || preview.Email != "member@example.com" || preview.Role != identity.WorkspaceMember {
		t.Fatalf("preview=%#v err=%v", preview, err)
	}

	replacement, err := service.InviteWorkspaceMember(t.Context(), principal, publicWorkspaceID, "MEMBER@example.com", identity.WorkspaceViewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.PreviewInvitation(t.Context(), first.Token); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("replaced invitation error=%v", err)
	}
	login, err := service.AcceptWorkspaceInvitation(t.Context(), replacement.Token, "Member One", "member password 123")
	if err != nil || login.Token == "" {
		t.Fatalf("accept result=%#v err=%v", login, err)
	}
	member, ok := service.Authenticate(t.Context(), login.Token)
	if !ok || !member.CanAccessWorkspace(publicWorkspaceID) {
		t.Fatalf("accepted principal=%#v ok=%t", member, ok)
	}
	if _, err = service.PreviewInvitation(t.Context(), replacement.Token); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("accepted invitation error=%v", err)
	}

	access, err := service.ListWorkspaceAccess(t.Context(), principal, publicWorkspaceID)
	if err != nil || len(access.Members) != 2 || len(access.Invitations) != 0 {
		t.Fatalf("access=%#v err=%v", access, err)
	}
	if err = service.UpdateWorkspaceMember(t.Context(), principal, publicWorkspaceID, member.SubjectID, identity.WorkspaceMember); err != nil {
		t.Fatal(err)
	}
	if err = service.UpdateWorkspaceMember(t.Context(), principal, publicWorkspaceID, admin.ID, identity.WorkspaceViewer); !errors.Is(err, identity.ErrLastWorkspaceAdmin) {
		t.Fatalf("last administrator demotion error=%v", err)
	}
	if err = service.RemoveWorkspaceMember(t.Context(), principal, publicWorkspaceID, member.SubjectID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.InviteWorkspaceMember(t.Context(), principal, publicWorkspaceID, "admin@example.com", identity.WorkspaceMember); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("existing member invite error=%v", err)
	}
}

func TestWorkspaceAccessRejectsNonAdministrator(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	publicWorkspaceID := mustPublicWorkspaceID(t, repository)
	now := identity.Now(service).UTC()
	viewer := identity.User{ID: "11111111-1111-4111-8111-111111111111", Email: "viewer@example.com", DisplayName: "Viewer", Status: identity.UserActive, PasswordHash: admin.PasswordHash, CreatedAt: now, UpdatedAt: now}
	if err = repository.CreateUser(t.Context(), viewer); err != nil {
		t.Fatal(err)
	}
	if err = repository.UpsertMembership(t.Context(), identity.Membership{UserID: viewer.ID, WorkspaceID: publicWorkspaceID, Role: identity.WorkspaceViewer, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: viewer.ID, Memberships: []identity.Membership{{UserID: viewer.ID, WorkspaceID: publicWorkspaceID, Role: identity.WorkspaceViewer}}}
	if _, err = service.ListWorkspaceAccess(t.Context(), principal, publicWorkspaceID); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("list error=%v", err)
	}
	if _, err = service.InviteWorkspaceMember(t.Context(), principal, publicWorkspaceID, "new@example.com", identity.WorkspaceMember); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("invite error=%v", err)
	}
	if _, err = service.CreateWorkspaceMember(t.Context(), principal, publicWorkspaceID, "new@example.com", "New Member", identity.WorkspaceMember); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("create member error=%v", err)
	}
}

func TestCreateWorkspaceMemberCreatesLoginWithoutLeakingPassword(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	_, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	principal, _ := servicePrincipal(t, service, "admin@example.com", "correct horse battery staple")
	workspaceID := mustPublicWorkspaceID(t, repository)
	created, err := service.CreateWorkspaceMember(t.Context(), principal, workspaceID, " NEW@example.com ", " New Member ", identity.WorkspaceViewer)
	if err != nil {
		t.Fatal(err)
	}
	if created.InitialPassword == "" || created.Member.Email != "new@example.com" || created.Member.DisplayName != "New Member" || created.Member.Role != identity.WorkspaceViewer {
		t.Fatalf("created = %#v", created)
	}
	login, err := service.Login(t.Context(), "new@example.com", created.InitialPassword)
	if err != nil {
		t.Fatalf("initial password cannot log in: %v", err)
	}
	member, ok := service.Authenticate(t.Context(), login.Token)
	if !ok || !member.CanAccessWorkspace(workspaceID) || member.CanManageWorkspace(workspaceID) {
		t.Fatalf("principal = %#v ok=%t", member, ok)
	}
	access, err := service.ListWorkspaceAccess(t.Context(), principal, workspaceID)
	if err != nil || len(access.Members) != 2 {
		t.Fatalf("access = %#v err=%v", access, err)
	}
	encoded, err := json.Marshal(access)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), created.InitialPassword) || strings.Contains(string(encoded), "argon2") {
		t.Fatalf("workspace access leaked credential: %s", encoded)
	}
	if _, err = service.CreateWorkspaceMember(t.Context(), principal, workspaceID, "NEW@example.com", "Replacement", identity.WorkspaceAdmin); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("duplicate email error = %v", err)
	}
	if _, err = service.Login(t.Context(), "new@example.com", created.InitialPassword); err != nil {
		t.Fatalf("duplicate create changed password: %v", err)
	}
}

func TestCreateWorkspaceMemberRejectsAdministratorOfAnotherWorkspace(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	now := identity.Now(service).UTC()
	otherOrg := identity.Organization{ID: "11111111-1111-4111-8111-111111111111", Slug: "other", Name: "Other", Status: identity.OrganizationActive, CreatedAt: now, UpdatedAt: now}
	otherWorkspace := identity.Workspace{ID: "22222222-2222-4222-8222-222222222222", OrganizationID: otherOrg.ID, Name: "Other Workspace", Status: "active", CreatedAt: now, UpdatedAt: now}
	if err = repository.CreateOrganization(t.Context(), otherOrg); err != nil {
		t.Fatal(err)
	}
	if err = repository.CreateWorkspace(t.Context(), otherWorkspace); err != nil {
		t.Fatal(err)
	}
	workspaceAdmin := identity.Principal{SubjectID: admin.ID, Memberships: []identity.Membership{{UserID: admin.ID, WorkspaceID: mustPublicWorkspaceID(t, repository), OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceAdmin}}}
	if _, err = service.CreateWorkspaceMember(t.Context(), workspaceAdmin, otherWorkspace.ID, "other@example.com", "Other", identity.WorkspaceMember); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("cross-workspace create error = %v", err)
	}
	if _, err = repository.FindUserByEmail(t.Context(), "other@example.com"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("cross-workspace create wrote account: %v", err)
	}
}

type failWorkspaceMembershipRepository struct{ identity.Repository }

func (r failWorkspaceMembershipRepository) WithTx(ctx context.Context, fn func(identity.Repository) error) error {
	return r.Repository.WithTx(ctx, func(tx identity.Repository) error {
		return fn(failWorkspaceMembershipRepository{Repository: tx})
	})
}

func (r failWorkspaceMembershipRepository) UpsertMembership(context.Context, identity.Membership) error {
	return errors.New("injected membership failure")
}

func TestCreateWorkspaceMemberRollsBackAccountWhenMembershipFails(t *testing.T) {
	base := identitytest.NewMemoryRepository()
	bootstrapService := identity.NewService(base)
	_, err := bootstrapService.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	principal, _ := servicePrincipal(t, bootstrapService, "admin@example.com", "correct horse battery staple")
	service := identity.NewService(failWorkspaceMembershipRepository{Repository: base})
	if _, err = service.CreateWorkspaceMember(t.Context(), principal, mustPublicWorkspaceID(t, base), "rollback@example.com", "Rollback", identity.WorkspaceMember); err == nil {
		t.Fatal("create unexpectedly succeeded")
	}
	if _, err = base.FindUserByEmail(t.Context(), "rollback@example.com"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("account was not rolled back: %v", err)
	}
}

func servicePrincipal(t *testing.T, service *identity.Service, email, password string) (identity.Principal, bool) {
	t.Helper()
	login, err := service.Login(t.Context(), email, password)
	if err != nil {
		t.Fatal(err)
	}
	return service.Authenticate(t.Context(), login.Token)
}
