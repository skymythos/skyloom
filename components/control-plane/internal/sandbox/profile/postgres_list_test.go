package environmentconfig_test

import (
	"reflect"
	"slices"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// onlyRepository 只暴露 Repository 接口，隐藏 PostgresRepository 的可选方法，让服务走读取全部环境的旧路径。
type onlyRepository struct{ ec.Repository }

func listFixture(t *testing.T) (*ec.PostgresRepository, *ec.Service, *ec.Service) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := ec.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	cipher, err := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	scoped, err := ec.New(repo, cipher, allowArtifacts{})
	if err != nil {
		t.Fatal(err)
	}
	all, err := ec.New(onlyRepository{repo}, cipher, allowArtifacts{})
	if err != nil {
		t.Fatal(err)
	}
	return repo, scoped, all
}

func environmentIDs(list []ec.Environment) []string {
	ids := make([]string, 0, len(list))
	for _, v := range list {
		ids = append(ids, v.ID)
	}
	return ids
}

func TestPostgresListEnvironmentsForWorkspaceMatchesFullScan(t *testing.T) {
	repo, scoped, full := listFixture(t)
	platformAdmin := iam.Principal{SubjectID: "root", Roles: []iam.Role{iam.RolePlatformAdmin}}
	member := func(subject, workspace string) iam.Principal {
		return iam.Principal{SubjectID: subject, PlatformRole: iam.PlatformRoleMember, WorkspaceIDs: []string{workspace}, Memberships: []iam.Membership{{UserID: subject, WorkspaceID: workspace, Role: iam.WorkspaceMember}}}
	}
	for _, v := range []ec.Environment{{Name: "Shared"}, {WorkspaceID: "ws-a", Name: "Prod A"}, {WorkspaceID: "ws-a", Name: "Dev A"}, {WorkspaceID: "ws-b", Name: "Prod B"}} {
		if _, err := scoped.SaveEnvironment(t.Context(), platformAdmin, ec.SaveEnvironmentRequest{Environment: v}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := repo.ListEnvironmentsForWorkspace(t.Context(), "ws-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range rows {
		if v.WorkspaceID != "" && v.WorkspaceID != "ws-a" {
			t.Fatalf("workspace read returned %q environment %q", v.WorkspaceID, v.Name)
		}
	}
	if empty, err := repo.ListEnvironmentsForWorkspace(t.Context(), "ws-none"); err != nil || empty == nil {
		t.Fatalf("a workspace without environments must return an empty list: %#v, %v", empty, err)
	}
	cases := []struct {
		name      string
		principal iam.Principal
		workspace string
	}{
		{"member of the workspace", member("alice", "ws-a"), "ws-a"},
		{"member of another workspace", member("bob", "ws-b"), "ws-b"},
		{"platform admin with a workspace", platformAdmin, "ws-a"},
		{"platform admin without a workspace", platformAdmin, ""},
		{"platform admin with an empty workspace", platformAdmin, "ws-none"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := scoped.ListEnvironments(t.Context(), tc.principal, tc.workspace)
			if err != nil {
				t.Fatal(err)
			}
			want, err := full.ListEnvironments(t.Context(), tc.principal, tc.workspace)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) || !slices.Equal(environmentIDs(got), environmentIDs(want)) {
				t.Fatalf("scoped read = %#v, full scan = %#v", got, want)
			}
		})
	}
}
