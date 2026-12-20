package identity_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestDeletedEmailReuseIsolation(t *testing.T) {
	t.Run("memory", func(t *testing.T) { testDeletedEmailReuse(t, identitytest.NewMemoryRepository()) })
	t.Run("postgres", func(t *testing.T) {
		pool, repo, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		testDeletedEmailReuse(t, repo)
	})
}

// 同邮箱连续删除、重建两次，旧 UUID 及其私有资料必须一直独立保存。
func testDeletedEmailReuse(t *testing.T, repo identity.Repository) {
	t.Helper()
	service := identity.NewService(repo)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	actor, err := service.ResolveActivePrincipal(t.Context(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	oldPassword := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	newPassword := base64.RawURLEncoding.EncodeToString([]byte("abcdef0123456789abcdef0123456789"))
	old, err := service.CreatePlatformAccount(t.Context(), actor, "reused@example.com", "Old Member", identity.PlatformRoleAdmin, oldPassword)
	if err != nil {
		t.Fatal(err)
	}
	workspaceID := mustPublicWorkspaceID(t, repo)
	invitation, err := service.InviteWorkspaceMember(t.Context(), actor, workspaceID, old.User.Email, identity.WorkspaceAdmin)
	if err != nil {
		t.Fatal(err)
	}
	seedEmailReusePrivateState(t, repo, old.User.UserID, workspaceID)
	login, err := service.Login(t.Context(), old.User.Email, oldPassword)
	if err != nil {
		t.Fatal(err)
	}
	assertEmailReuseRollback(t, repo, old.User.UserID, admin.ID)
	if err := service.DeleteUser(t.Context(), actor, old.User.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.FindUserByEmail(t.Context(), strings.ToUpper(old.User.Email)); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("deleted email must be available: %v", err)
	}
	current, err := service.CreatePlatformAccount(t.Context(), actor, " REUSED@example.com ", "New Member", identity.PlatformRoleMember, newPassword)
	if err != nil {
		t.Fatalf("create same email after delete: %v", err)
	}
	assertEmailReuseIsolation(t, service, repo, old.User.UserID, current.User.UserID, old.User.Email, oldPassword, newPassword, login.Token)
	if _, err := service.AcceptWorkspaceInvitation(t.Context(), invitation.Token, "New Member", newPassword); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("old invitation must not grant access to replacement: %v", err)
	}
	if pg, ok := repo.(*identity.PostgresRepository); ok {
		if err := pg.Migrate(t.Context()); err != nil {
			t.Fatalf("migration replay with duplicate tombstone email: %v", err)
		}
	}
	if err := service.DeleteUser(t.Context(), actor, old.User.UserID); err != nil {
		t.Fatalf("repeated old delete: %v", err)
	}
	if err := service.DeleteUser(t.Context(), actor, current.User.UserID); err != nil {
		t.Fatal(err)
	}
	third, err := service.CreatePlatformAccount(t.Context(), actor, old.User.Email, "Third Member", identity.PlatformRoleMember, newPassword)
	if err != nil || third.User.UserID == old.User.UserID || third.User.UserID == current.User.UserID {
		t.Fatalf("second replacement must have another UUID: result=%+v err=%v", third.User, err)
	}
	found, err := repo.FindUserByEmail(t.Context(), old.User.Email)
	if err != nil || found.ID != third.User.UserID {
		t.Fatalf("email lookup must select current UUID: user=%+v err=%v", found, err)
	}
}

func seedEmailReusePrivateState(t *testing.T, repo identity.Repository, userID, workspaceID string) {
	t.Helper()
	now := time.Now().UTC()
	if err := repo.SetSystemAdmin(t.Context(), userID, true); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertMembership(t.Context(), identity.Membership{UserID: userID, WorkspaceID: workspaceID, Role: identity.WorkspaceAdmin, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveAccountProfile(t.Context(), identity.AccountProfile{UserID: userID, DisplayName: "Old Member", Department: "private department", Language: "en", Theme: "dark", Timezone: "UTC", UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SavePersonalInstructions(t.Context(), identity.PersonalInstructions{UserID: userID, Text: "old private instructions", Enabled: true, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateIdentityLink(t.Context(), identity.IdentityLink{OrganizationID: identity.DefaultOrganizationID, ConnectionID: "reuse", Provider: "lark", ExternalTenantID: "tenant", Issuer: "issuer", Subject: "old-subject", UserID: userID, Status: "active", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

func assertEmailReuseIsolation(t *testing.T, service *identity.Service, repo identity.Repository, oldID, newID, email, oldPassword, newPassword, oldToken string) {
	t.Helper()
	if newID == "" || newID == oldID {
		t.Fatal("replacement reused old UUID")
	}
	principal, err := service.ResolveActivePrincipal(t.Context(), newID)
	if err != nil || principal.CanGovernTeam() || principal.PlatformRole != identity.PlatformRoleMember || len(principal.Memberships) != 0 {
		t.Fatalf("replacement inherited permissions: principal=%+v err=%v", principal, err)
	}
	if _, ok := service.Authenticate(t.Context(), oldToken); ok {
		t.Fatal("old session survived replacement")
	}
	if _, err := service.Login(t.Context(), email, oldPassword); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("old password must not authenticate replacement: %v", err)
	}
	login, err := service.Login(t.Context(), email, newPassword)
	if err != nil {
		t.Fatalf("new credentials must authenticate: %v", err)
	}
	loggedIn, ok := service.Authenticate(t.Context(), login.Token)
	if !ok || loggedIn.SubjectID != newID {
		t.Fatalf("new credentials must resolve new UUID: principal=%+v ok=%v", loggedIn, ok)
	}
	old, err := repo.FindUserByID(t.Context(), oldID)
	if err != nil || old.Status != identity.UserDeleted || old.Email != email || old.DeletedAt == nil {
		t.Fatalf("historical tombstone changed: user=%+v err=%v", old, err)
	}
	old.Status, old.DeletedAt, old.DeletedBy = identity.UserActive, nil, ""
	if _, err := repo.SaveUser(t.Context(), old, old.Revision); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("old UUID must remain terminal after replacement: %v", err)
	}
	profile, err := repo.GetAccountProfile(t.Context(), oldID)
	if err != nil || profile.Department != "private department" {
		t.Fatalf("old private data must remain under old UUID: %+v err=%v", profile, err)
	}
	if _, err := repo.GetAccountProfile(t.Context(), newID); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("replacement inherited old profile: %v", err)
	}
	instructions, err := service.GetPersonalInstructions(t.Context(), principal)
	if err != nil || instructions.Text != "" || instructions.Revision != 0 {
		t.Fatalf("replacement inherited old instructions: %+v err=%v", instructions, err)
	}
	history, err := service.ListPersonalInstructionVersions(t.Context(), principal)
	if err != nil || len(history) != 0 {
		t.Fatalf("replacement inherited instruction history: %+v err=%v", history, err)
	}
	links, err := repo.CountActiveIdentityLinks(t.Context(), identity.DefaultOrganizationID, "lark")
	if err != nil || links != 0 {
		t.Fatalf("old external identity survived: count=%d err=%v", links, err)
	}
	snapshot, err := service.DataPlaneIdentitySnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, user := range snapshot.Users {
		if user.Subject == oldID {
			t.Fatal("snapshot retained deleted subject")
		}
		if user.Subject == newID {
			found = true
			if user.PlatformRole != identity.PlatformRoleMember || len(user.WorkspaceMemberships) != 0 {
				t.Fatalf("data plane inherited permissions: %+v", user)
			}
		}
	}
	if !found {
		t.Fatal("snapshot missing replacement subject")
	}
}

// 在同一事务中删除并重建后回滚，邮箱、旧权限都必须指向原账号。
func assertEmailReuseRollback(t *testing.T, repo identity.Repository, oldID, adminID string) {
	t.Helper()
	rollback := errors.New("rollback email reuse")
	err := repo.WithTx(t.Context(), func(tx identity.Repository) error {
		old, err := tx.FindUserByID(t.Context(), oldID)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		old.Status, old.DeletedAt, old.DeletedBy = identity.UserDeleted, &now, adminID
		if _, err := tx.SaveUser(t.Context(), old, old.Revision); err != nil {
			return err
		}
		if err := tx.RevokeUserAccess(t.Context(), oldID, now); err != nil {
			return err
		}
		old.ID, old.Status, old.DeletedAt, old.DeletedBy = "00000000-0000-4000-8000-000000000201", identity.UserActive, nil, ""
		if err := tx.CreateUser(t.Context(), old); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("email reuse transaction failed before rollback: %v", err)
	}
	old, err := repo.FindUserByID(t.Context(), oldID)
	if err != nil || old.Status != identity.UserActive {
		t.Fatalf("rollback changed old user: %+v err=%v", old, err)
	}
	found, err := repo.FindUserByEmail(t.Context(), old.Email)
	if err != nil || found.ID != oldID {
		t.Fatalf("rollback lost old email reservation: %+v err=%v", found, err)
	}
	memberships, err := repo.ListMemberships(t.Context(), oldID)
	if err != nil || len(memberships) != 1 {
		t.Fatalf("rollback lost old membership: %+v err=%v", memberships, err)
	}
}

func TestUndeletedEmailRemainsReserved(t *testing.T) {
	for _, status := range []identity.UserStatus{identity.UserActive, identity.UserSuspended, identity.UserDeactivated} {
		t.Run(string(status), func(t *testing.T) {
			repo := identitytest.NewMemoryRepository()
			old := identity.User{ID: "old", Email: "reserved@example.com", Status: status}
			if err := repo.CreateUser(t.Context(), old); err != nil {
				t.Fatal(err)
			}
			if err := repo.CreateUser(t.Context(), identity.User{ID: "new", Email: "RESERVED@example.com", Status: identity.UserActive}); !errors.Is(err, identity.ErrConflict) {
				t.Fatalf("%s email must remain unique: %v", status, err)
			}
		})
	}
}
