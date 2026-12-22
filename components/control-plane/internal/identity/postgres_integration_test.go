package identity_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresBootstrapPersistsDottedOrganizationSlug(t *testing.T) {
	databaseURL := pgtest.Isolated(t)
	pool, repository, err := identity.OpenPostgres(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	service := identity.NewService(repository)
	if _, err = service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "apigo.ai", OrganizationSlug: "apigo.ai"}); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("replay migration: %v", err)
	}
	organization, err := repository.FindOrganization(t.Context(), identity.DefaultOrganizationID)
	if err != nil || organization.Slug != "apigo.ai" {
		t.Fatalf("organization=%#v err=%v", organization, err)
	}
	workspaces, err := repository.ListWorkspaces(t.Context(), identity.DefaultOrganizationID, false)
	if err != nil || len(workspaces) != 1 || workspaces[0].ID == legacyPublicWorkspaceID || workspaces[0].Name != identity.DefaultWorkspaceName || !workspaces[0].Public {
		t.Fatalf("workspaces=%#v err=%v", workspaces, err)
	}
}

func TestPostgresResolveDisplayNamesOmitsDeletedAndMissingUsers(t *testing.T) {
	databaseURL := pgtest.Isolated(t)
	pool, repository, err := identity.OpenPostgres(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	actor, err := service.ResolveActivePrincipal(t.Context(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	active := identity.User{ID: "00000000-0000-4000-8000-000000000101", Email: "active@example.com", DisplayName: "Active Author", Status: identity.UserActive, CreatedAt: now, UpdatedAt: now}
	deleted := identity.User{ID: "00000000-0000-4000-8000-000000000102", Email: "deleted@example.com", DisplayName: "Former Author", Status: identity.UserActive, CreatedAt: now, UpdatedAt: now}
	for _, user := range []identity.User{active, deleted} {
		if err := repository.CreateUser(t.Context(), user); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.DeleteUser(t.Context(), actor, deleted.ID); err != nil {
		t.Fatal(err)
	}
	names, err := repository.ResolveDisplayNames(t.Context(), []string{active.ID, deleted.ID, "00000000-0000-4000-8000-000000000103"})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[active.ID] != active.DisplayName {
		t.Fatalf("display names = %#v", names)
	}
}

func TestPostgresDeleteUserTombstoneAndRollback(t *testing.T) {
	databaseURL := pgtest.Isolated(t)
	pool, repository, err := identity.OpenPostgres(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	service := identity.NewService(repository)
	admin, err := service.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	actor, err := service.ResolveActivePrincipal(t.Context(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	workspaceID := mustPublicWorkspaceID(t, repository)
	now := time.Now().UTC()
	hash, err := identity.HashPassword("member password long enough")
	if err != nil {
		t.Fatal(err)
	}
	member := identity.User{ID: "00000000-0000-4000-8000-000000000094", Email: "former@example.com", DisplayName: "Former Member", Status: identity.UserActive, PasswordHash: hash, CreatedAt: now, UpdatedAt: now}
	if err = repository.CreateUser(t.Context(), member); err != nil {
		t.Fatal(err)
	}
	if err = repository.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: member.ID, Role: identity.PlatformRoleMember, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err = repository.UpsertMembership(t.Context(), identity.Membership{UserID: member.ID, WorkspaceID: workspaceID, Role: identity.WorkspaceMember, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	link := identity.IdentityLink{OrganizationID: identity.DefaultOrganizationID, ConnectionID: "conn", Provider: "lark", ExternalTenantID: "tenant", Issuer: "issuer", Subject: "subject", UserID: member.ID, Status: "active", CreatedAt: now}
	if err = repository.CreateIdentityLink(t.Context(), link); err != nil {
		t.Fatal(err)
	}
	login, err := service.Login(t.Context(), member.Email, "member password long enough")
	if err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback")
	if err = repository.WithTx(t.Context(), func(tx identity.Repository) error {
		user, e := tx.FindUserByID(t.Context(), member.ID)
		if e != nil {
			return e
		}
		user.Status, user.DeletedAt, user.DeletedBy = identity.UserDeleted, &now, admin.ID
		if _, e = tx.SaveUser(t.Context(), user, user.Revision); e != nil {
			return e
		}
		if e = tx.RevokeUserAccess(t.Context(), member.ID, now); e != nil {
			return e
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("transaction rollback error=%v", err)
	}
	before, err := repository.FindUserByID(t.Context(), member.ID)
	if err != nil || before.Status != identity.UserActive {
		t.Fatalf("rolled back user=%#v err=%v", before, err)
	}
	if _, err = repository.FindIdentityLink(t.Context(), link.OrganizationID, link.ConnectionID, link.Provider, link.ExternalTenantID, link.Issuer, link.Subject); err != nil {
		t.Fatalf("rolled back link: %v", err)
	}
	if err = service.DeleteUser(t.Context(), actor, member.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := service.Authenticate(t.Context(), login.Token); ok {
		t.Fatal("session survived deletion")
	}
	if _, err = service.Login(t.Context(), member.Email, "member password long enough"); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("deleted account login error=%v", err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("migration replay: %v", err)
	}
	stored, err := repository.FindUserByID(t.Context(), member.ID)
	if err != nil || stored.Status != identity.UserDeleted || stored.DeletedAt == nil || stored.DeletedBy != admin.ID {
		t.Fatalf("persisted tombstone=%#v err=%v", stored, err)
	}
	if _, err = repository.FindIdentityLink(t.Context(), link.OrganizationID, link.ConnectionID, link.Provider, link.ExternalTenantID, link.Issuer, link.Subject); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("revoked identity link error=%v", err)
	}
	count, err := repository.CountOrganizationMembers(t.Context(), identity.DefaultOrganizationID)
	if err != nil || count != 1 {
		t.Fatalf("migration restored deleted membership: count=%d err=%v", count, err)
	}
	if err = repository.UpsertMembership(t.Context(), identity.Membership{UserID: member.ID, WorkspaceID: workspaceID, Role: identity.WorkspaceMember, CreatedAt: now}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("deleted user regrant error=%v", err)
	}
}

func TestPostgresExternalIdentityLinkAndLogin(t *testing.T) {
	databaseURL := pgtest.Isolated(t)
	pool, repository, err := identity.OpenPostgres(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	workspaceID := legacyPublicWorkspaceID
	if err = pool.QueryRow(t.Context(), `INSERT INTO workspaces(id,organization_id,name,is_public,created_at,updated_at) VALUES($1,$2,'Public',true,now(),now()) ON CONFLICT (organization_id) WHERE is_public DO UPDATE SET updated_at=workspaces.updated_at RETURNING id`, legacyPublicWorkspaceID, identity.DefaultOrganizationID).Scan(&workspaceID); err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().UnixNano()
	service := identity.NewService(repository)
	loginOrganizations, err := service.ListLoginOrganizations(t.Context())
	foundDefault := false
	for _, organization := range loginOrganizations {
		foundDefault = foundDefault || organization.ID == identity.DefaultOrganizationID
	}
	if err != nil || !foundDefault {
		t.Fatalf("public organization list=%#v err=%v", loginOrganizations, err)
	}
	external := identity.ExternalIdentity{
		ConnectionID:    fmt.Sprintf("lark-integration-%d", suffix),
		Provider:        "lark",
		Issuer:          fmt.Sprintf("tenant-%d", suffix),
		Subject:         fmt.Sprintf("subject-%d", suffix),
		ExternalUnionID: fmt.Sprintf("on-union-%d", suffix),
		Email:           fmt.Sprintf("external-%d@example.com", suffix),
		DisplayName:     "External Member",
	}
	login, err := service.ExternalLogin(t.Context(), external, identity.ExternalLoginConfig{AutoProvision: true})
	if err != nil {
		t.Fatal(err)
	}
	principal, ok := service.Authenticate(t.Context(), login.Token)
	if !ok || principal.Email != external.Email || !principal.CanAccessWorkspace(workspaceID) {
		t.Fatalf("principal=%#v ok=%t", principal, ok)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", principal.SubjectID)
	})
	link, err := repository.FindIdentityLink(t.Context(), identity.DefaultOrganizationID, external.ConnectionID, external.Provider, external.Issuer, external.Issuer, external.Subject)
	if err != nil || link.UserID != principal.SubjectID || link.ExternalUnionID != external.ExternalUnionID {
		t.Fatalf("link=%#v err=%v", link, err)
	}
	byUnion, err := service.ResolveLinkedPrincipalByUnionID(t.Context(), identity.DefaultOrganizationID, "feishu", external.Issuer, external.ExternalUnionID)
	if err != nil || byUnion.SubjectID != principal.SubjectID {
		t.Fatalf("ResolveLinkedPrincipalByUnionID = (%#v, %v)", byUnion, err)
	}
	if err = repository.CreateIdentityLink(t.Context(), link); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("duplicate link error=%v", err)
	}
}

func TestPostgresServiceUserPersistsKindAndRefusesLogin(t *testing.T) {
	databaseURL := pgtest.Isolated(t)
	pool, repository, err := identity.OpenPostgres(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("replay migration: %v", err)
	}
	service := identity.NewService(repository)
	suffix := time.Now().UnixNano()
	adminID, workspaceID := seedPostgresWorkspaceAdmin(t, pool, repository, suffix)
	user := seedServiceUser(t, repository, workspaceID, "Cowork Bot")
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", user.ID) })
	stored, err := repository.FindUserByID(t.Context(), user.ID)
	if err != nil || stored.Kind != identity.UserKindService || stored.Status != identity.UserActive {
		t.Fatalf("stored=%#v err=%v", stored, err)
	}
	principal, err := service.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil || !principal.IsService() || !principal.CanAccessWorkspace(workspaceID) {
		t.Fatalf("principal=%#v err=%v", principal, err)
	}
	if _, err = service.Login(t.Context(), user.Email, "irrelevant password"); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("login error=%v", err)
	}
	if _, err = pool.Exec(t.Context(), "UPDATE users SET kind='robot' WHERE id=$1", user.ID); err == nil {
		t.Fatal("kind check constraint is missing")
	}
	members, err := repository.ListWorkspaceMembers(t.Context(), workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]identity.UserKind{}
	for _, member := range members {
		kinds[member.UserID] = member.Kind
	}
	if kinds[adminID] != identity.UserKindHuman || len(kinds) != 1 {
		t.Fatalf("member kinds=%#v", kinds)
	}
	adminPrincipal, err := service.ResolveActivePrincipal(t.Context(), adminID)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.UpdateWorkspaceMember(t.Context(), adminPrincipal, workspaceID, user.ID, identity.WorkspaceAdmin); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("update service member error=%v", err)
	}
	// 迁移把助手的服务用户停用后，它不能再作为任何身份运行。
	user.Status, user.UpdatedAt = identity.UserDeactivated, time.Now().UTC()
	if _, err = repository.SaveUser(t.Context(), user, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ResolveActivePrincipal(t.Context(), user.ID); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("disabled principal error=%v", err)
	}
}

// seedPostgresWorkspaceAdmin creates a human platform administrator and a
// dedicated Workspace without depending on the single-shot Bootstrap flow.
func seedPostgresWorkspaceAdmin(t *testing.T, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, repository *identity.PostgresRepository, suffix int64) (string, string) {
	t.Helper()
	now := time.Now().UTC()
	adminID, err := identity.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO organizations(id,slug,name,status,revision,created_at,updated_at) VALUES($1,'acme','Acme','active',1,$2,$2) ON CONFLICT (id) DO NOTHING`, identity.DefaultOrganizationID, now); err != nil {
		t.Fatal(err)
	}
	if err = repository.CreateUser(t.Context(), identity.User{ID: adminID, Email: fmt.Sprintf("service-admin-%d@example.com", suffix), DisplayName: "Admin", Status: identity.UserActive, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", adminID) })
	workspaceID := fmt.Sprintf("service-user-workspace-%d", suffix)
	if err = repository.CreateWorkspace(t.Context(), identity.Workspace{ID: workspaceID, OrganizationID: identity.DefaultOrganizationID, Name: "Service Users", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM workspaces WHERE id=$1", workspaceID) })
	if err = repository.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: adminID, Role: identity.OrganizationMember, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err = repository.UpsertMembership(t.Context(), identity.Membership{UserID: adminID, WorkspaceID: workspaceID, OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceAdmin, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return adminID, workspaceID
}

func openLegacyIdentitySchema(t *testing.T) (*pgxpool.Pool, *identity.PostgresRepository) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cutoff := slices.Index(identity.IdentityMigrations, identity.DefaultWorkspaceNameMigration)
	if cutoff < 0 {
		t.Fatal("DefaultWorkspaceNameMigration not found in IdentityMigrations")
	}
	for _, migration := range identity.IdentityMigrations[:cutoff] {
		if _, err = pool.Exec(t.Context(), migration); err != nil {
			t.Fatal(err)
		}
	}
	return pool, identity.NewPostgresRepository(pool)
}

func TestPostgresDefaultWorkspaceNameMigrationPreservesCustomNamesAndReplaysOnce(t *testing.T) {
	ctx := t.Context()
	pool, repository := openLegacyIdentitySchema(t)
	now := time.Now().UTC()
	adminID, err := identity.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.CreateUser(ctx, identity.User{ID: adminID, Email: "mig-admin@example.com", DisplayName: "Admin", Status: identity.UserActive, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, ws := range []identity.Workspace{
		{ID: "ws-default", OrganizationID: identity.DefaultOrganizationID, Name: "Public", Region: "default", Status: "active", Revision: 1, Public: true, CreatedAt: now, UpdatedAt: now},
		{ID: "ws-regular", OrganizationID: identity.DefaultOrganizationID, Name: "Public", Region: "default", Status: "active", Revision: 1, Public: false, CreatedAt: now, UpdatedAt: now},
	} {
		if err = repository.CreateWorkspace(ctx, ws); err != nil {
			t.Fatal(err)
		}
	}
	if err = repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	migrated, err := repository.FindWorkspace(ctx, "ws-default")
	if err != nil || migrated.Name != identity.DefaultWorkspaceName || migrated.Revision != 2 {
		t.Fatalf("migrated default workspace=%#v err=%v", migrated, err)
	}
	regular, err := repository.FindWorkspace(ctx, "ws-regular")
	if err != nil || regular.Name != "Public" || regular.Revision != 1 {
		t.Fatalf("regular workspace mutated=%#v err=%v", regular, err)
	}
	admin := identity.Principal{SubjectID: adminID, PlatformRole: identity.PlatformRoleAdmin, Roles: []identity.Role{identity.RolePlatformAdmin, identity.RoleSystemAdmin}}
	if _, err = identity.NewService(repository).UpdateWorkspaceSettings(ctx, admin, identity.UpdateWorkspaceInput{WorkspaceID: "ws-default", Name: "Public", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	afterReplay, err := repository.FindWorkspace(ctx, "ws-default")
	if err != nil || afterReplay.Name != "Public" || afterReplay.Revision != 3 {
		t.Fatalf("replay overwrote custom rename: %#v err=%v", afterReplay, err)
	}
	_, customRepo := openLegacyIdentitySchema(t)
	if err = customRepo.CreateWorkspace(ctx, identity.Workspace{ID: "ws-custom", OrganizationID: identity.DefaultOrganizationID, Name: "研发空间", Region: "default", Status: "active", Revision: 3, Public: true, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err = customRepo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	custom, err := customRepo.FindWorkspace(ctx, "ws-custom")
	if err != nil || custom.Name != "研发空间" || custom.Revision != 3 {
		t.Fatalf("custom renamed default workspace=%#v err=%v", custom, err)
	}
	_ = pool
}
