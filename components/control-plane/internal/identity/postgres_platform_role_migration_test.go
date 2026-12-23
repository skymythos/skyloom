package identity_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

type platformRoleMigrationCase struct {
	name          string
	workspaceRole identity.WorkspaceRole
	existingRole  identity.PlatformRole
	legacyAdmin   bool
	wantRole      identity.PlatformRole
	userID        string
}

// 从尚无组织表的真实旧结构升级，不能把工作区管理员提升为平台管理员。
func TestPostgresWorkspaceRoleBackfillDoesNotGrantPlatformRole(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := identity.NewPostgresRepository(pool)
	for _, migration := range []string{identity.IdentityMigration, identity.ExternalIdentityMigration} {
		if _, err := pool.Exec(t.Context(), migration); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,created_at) VALUES('legacy-team','Legacy Team',now())`); err != nil {
		t.Fatal(err)
	}
	tests := []platformRoleMigrationCase{
		{name: "workspace admin", workspaceRole: identity.WorkspaceAdmin, wantRole: identity.PlatformRoleMember},
		{name: "workspace member", workspaceRole: identity.WorkspaceMember, wantRole: identity.PlatformRoleMember},
		{name: "workspace viewer", workspaceRole: identity.WorkspaceViewer, wantRole: identity.PlatformRoleMember},
		{name: "no workspace", wantRole: identity.PlatformRoleMember},
		{name: "system admin with workspace", workspaceRole: identity.WorkspaceAdmin, legacyAdmin: true, wantRole: identity.PlatformRoleAdmin},
		{name: "system admin without workspace", legacyAdmin: true, wantRole: identity.PlatformRoleAdmin},
	}
	seedPlatformRoleMigrationCases(t, repository, tests)
	checkPlatformRoleMigrationReplays(t, repository, tests)
}

func TestPostgresPlatformRoleBackfillPreservesExplicitRoles(t *testing.T) {
	pool, repository, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := repository.CreateWorkspace(t.Context(), identity.Workspace{ID: "legacy-team", OrganizationID: identity.DefaultOrganizationID, Name: "Legacy Team", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	tests := []platformRoleMigrationCase{
		{name: "member", workspaceRole: identity.WorkspaceAdmin, existingRole: identity.PlatformRoleMember, wantRole: identity.PlatformRoleMember},
		{name: "member with legacy marker", workspaceRole: identity.WorkspaceAdmin, existingRole: identity.PlatformRoleMember, legacyAdmin: true, wantRole: identity.PlatformRoleMember},
		{name: "operations", workspaceRole: identity.WorkspaceAdmin, existingRole: identity.PlatformRoleOperations, wantRole: identity.PlatformRoleOperations},
		{name: "operations with legacy marker", workspaceRole: identity.WorkspaceAdmin, existingRole: identity.PlatformRoleOperations, legacyAdmin: true, wantRole: identity.PlatformRoleOperations},
		{name: "admin", workspaceRole: identity.WorkspaceViewer, existingRole: identity.PlatformRoleAdmin, wantRole: identity.PlatformRoleAdmin},
		{name: "missing platform member", workspaceRole: identity.WorkspaceAdmin, wantRole: identity.PlatformRoleMember},
	}
	seedPlatformRoleMigrationCases(t, repository, tests)
	checkPlatformRoleMigrationReplays(t, repository, tests)
}

func seedPlatformRoleMigrationCases(t *testing.T, repository *identity.PostgresRepository, tests []platformRoleMigrationCase) {
	t.Helper()
	hash, err := identity.HashPassword("migration test password")
	if err != nil {
		t.Fatal(err)
	}
	for index := range tests {
		test := &tests[index]
		test.userID = fmt.Sprintf("00000000-0000-4000-8000-%012d", index+100)
		if err := identity.ExecForTest(t.Context(), repository, `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,$3,'active',$4,now(),now())`, test.userID, fmt.Sprintf("migration-%d@example.com", index), test.name, hash); err != nil {
			t.Fatal(err)
		}
		if test.workspaceRole != "" {
			if err := identity.ExecForTest(t.Context(), repository, `INSERT INTO workspace_memberships(user_id,workspace_id,role,created_at) VALUES($1,'legacy-team',$2,now())`, test.userID, test.workspaceRole); err != nil {
				t.Fatal(err)
			}
		}
		if test.legacyAdmin {
			if err := repository.SetSystemAdmin(t.Context(), test.userID, true); err != nil {
				t.Fatal(err)
			}
		}
		if test.existingRole == "" {
			continue
		}
		if err := repository.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: test.userID, Role: test.existingRole, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
}

func checkPlatformRoleMigrationReplays(t *testing.T, repository *identity.PostgresRepository, tests []platformRoleMigrationCase) {
	t.Helper()
	tokens := make(map[string]string, len(tests))
	for replay := range 2 {
		if err := repository.Migrate(t.Context()); err != nil {
			t.Fatalf("migration %d: %v", replay+1, err)
		}
		service := identity.NewService(repository)
		for index, test := range tests {
			t.Run(fmt.Sprintf("%s/replay-%d", test.name, replay+1), func(t *testing.T) {
				if tokens[test.userID] == "" {
					login, err := service.Login(t.Context(), fmt.Sprintf("migration-%d@example.com", index), "migration test password")
					if err != nil {
						t.Fatal(err)
					}
					tokens[test.userID] = login.Token
				}
				principal, ok := service.Authenticate(t.Context(), tokens[test.userID])
				if !ok {
					t.Fatal("migrated account cannot authenticate")
				}
				assertMigratedPlatformRole(t, principal, test)
			})
		}
	}
}

func assertMigratedPlatformRole(t *testing.T, principal identity.Principal, test platformRoleMigrationCase) {
	t.Helper()
	if principal.PlatformRole != test.wantRole {
		t.Errorf("platform role = %q, want %q", principal.PlatformRole, test.wantRole)
	}
	wantOperate := test.wantRole == identity.PlatformRoleAdmin || test.wantRole == identity.PlatformRoleOperations
	wantGovern := test.wantRole == identity.PlatformRoleAdmin
	if principal.CanOperatePlatform() != wantOperate || principal.HasRole(identity.RoleSystemAdmin) != wantOperate || principal.CanGovernTeam() != wantGovern {
		t.Errorf("platform permissions: operate=%t system_admin=%t govern=%t, want operate=%t govern=%t", principal.CanOperatePlatform(), principal.HasRole(identity.RoleSystemAdmin), principal.CanGovernTeam(), wantOperate, wantGovern)
	}
	wantManage := wantGovern || test.workspaceRole == identity.WorkspaceAdmin
	if principal.CanManageWorkspace("legacy-team") != wantManage || principal.CanManageWorkspace("unrelated-team") != wantGovern {
		t.Errorf("workspace permissions: own=%t unrelated=%t, want own=%t unrelated=%t", principal.CanManageWorkspace("legacy-team"), principal.CanManageWorkspace("unrelated-team"), wantManage, wantGovern)
	}
	var workspaceRole identity.WorkspaceRole
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == "legacy-team" {
			workspaceRole = membership.Role
		}
	}
	if workspaceRole != test.workspaceRole {
		t.Errorf("workspace role = %q, want %q", workspaceRole, test.workspaceRole)
	}
}
