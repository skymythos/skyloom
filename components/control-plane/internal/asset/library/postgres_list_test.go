package assetlibrary_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type listFixture struct {
	t          *testing.T
	pool       *pgxpool.Pool
	repository *assetlibrary.PostgresRepository
	author     string
	other      string
	workspace  string
	clock      time.Time
}

func newListFixture(t *testing.T) *listFixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := assetlibrary.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := &listFixture{t: t, pool: pool, repository: repository, author: uuid.NewString(), other: uuid.NewString(), workspace: "list-" + uuid.NewString(), clock: time.Now().UTC().Truncate(time.Microsecond)}
	for _, id := range []string{f.author, f.other} {
		f.exec(`INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'List User','active','test',$3,$3)`, id, id+"@example.test", f.clock)
	}
	f.exec(`INSERT INTO workspaces(id,name,is_public,created_at,organization_id,region,status,revision,updated_at) VALUES($1,'List Test',false,$2,$3,'test','active',1,$2)`, f.workspace, f.clock, identity.DefaultOrganizationID)
	return f
}

func (f *listFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), query, args...); err != nil {
		f.t.Fatal(err)
	}
}

// add 创建一个资产。releases 为 0 时只有草稿；否则再保存一次，写入 Release 和维护者。
func (f *listFixture) add(kind assetlibrary.Kind, scope assetlibrary.Scope, name string, releases int, maintainers []string) assetlibrary.Asset {
	f.t.Helper()
	f.clock = f.clock.Add(time.Second)
	value := assetlibrary.Asset{ID: uuid.NewString(), Kind: kind, Name: name, DisplayName: "Display " + name, Scope: scope, Status: assetlibrary.StatusActive, AuthorUserID: f.author, OriginWorkspaceID: f.workspace, MaintenanceWorkspaceID: f.workspace, Revision: 1, CreatedAt: f.clock, UpdatedAt: f.clock,
		Draft: &assetlibrary.Draft{Content: []byte(`{"name":"` + name + `"}`), Revision: 1, UpdatedBy: f.author, UpdatedAt: f.clock}}
	created, err := f.repository.Create(f.t.Context(), value)
	if err != nil {
		f.t.Fatal(err)
	}
	if releases == 0 && len(maintainers) == 0 {
		return created
	}
	next := created.Clone()
	next.Revision++
	next.MaintainerUserIDs = maintainers
	for index := range releases {
		version := fmt.Sprintf("1.%d.0", index)
		next.Releases = append(next.Releases, assetlibrary.Release{ID: uuid.NewString(), AssetID: created.ID, Version: version, Scope: scope, WorkspaceID: f.workspace, Content: []byte(`{"v":"` + version + `"}`), Digest: fmt.Sprintf("%064x", index+1), Notes: "notes " + version, PublishedBy: f.author, PublishedAt: f.clock.Add(time.Duration(index) * time.Minute)})
		next.LatestVersion = version
	}
	saved, err := f.repository.Save(f.t.Context(), next, created.Revision, "asset.promoted")
	if err != nil {
		f.t.Fatal(err)
	}
	return saved
}

// 批量读取的结果必须与逐个 Get 逐字段相同，包括草稿、Release、维护者、顺序和空值。
func TestPostgresListMatchesPerAssetGet(t *testing.T) {
	f := newListFixture(t)
	f.add(assetlibrary.KindFlow, assetlibrary.ScopeWorkspace, "workspace-draft-only", 0, nil)
	f.add(assetlibrary.KindSkill, assetlibrary.ScopeWorkspace, "workspace-released", 3, []string{f.other, f.author})
	f.add(assetlibrary.KindFlow, assetlibrary.ScopeWorkspace, "workspace-flow", 2, []string{f.other})
	f.add(assetlibrary.KindAgent, assetlibrary.ScopeWorkspace, "workspace-agent", 1, nil)
	f.add(assetlibrary.KindMCP, assetlibrary.ScopePublic, "public-mcp", 2, []string{f.author})
	f.add(assetlibrary.KindFlow, assetlibrary.ScopePublic, "public-flow", 1, nil)
	unpublished := f.add(assetlibrary.KindFlow, assetlibrary.ScopeWorkspace, "workspace-deleted", 0, nil)
	f.exec(`UPDATE marketplace_assets SET status='deleted' WHERE id=$1`, unpublished.ID)
	cases := []assetlibrary.ListFilter{
		{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: f.workspace, Kind: assetlibrary.KindSkill},
		{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: f.workspace},
		{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: f.workspace, Kind: assetlibrary.KindAgent},
		{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "missing"},
		{Scope: assetlibrary.ScopePublic},
		{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindMCP},
	}
	for index, filter := range cases {
		t.Run(fmt.Sprintf("%d-%s", index, filter.Scope), func(t *testing.T) {
			got, err := f.repository.List(t.Context(), filter)
			if err != nil {
				t.Fatal(err)
			}
			ids := f.referenceIDs(filter)
			want := make([]assetlibrary.Asset, 0, len(ids))
			for _, id := range ids {
				value, getErr := f.repository.Get(t.Context(), id)
				if getErr != nil {
					t.Fatal(getErr)
				}
				want = append(want, value)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("batched list differs from per-asset reads\n got: %#v\nwant: %#v", got, want)
			}
		})
	}
	f.expectShapes(t)
	all, err := f.repository.List(t.Context(), assetlibrary.ListFilter{Scope: assetlibrary.ScopePublic})
	if err != nil || len(all) != 2 || len(all[0].Releases) == 0 || all[0].Draft == nil {
		t.Fatalf("public list = %#v, %v", all, err)
	}
	if _, err = f.repository.List(t.Context(), assetlibrary.ListFilter{Scope: "self"}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("invalid scope err = %v", err)
	}
}

// referenceIDs 用与 List 相同的筛选条件和顺序选出资产 ID，作为逐个 Get 的对照。
func (f *listFixture) referenceIDs(filter assetlibrary.ListFilter) []string {
	f.t.Helper()
	query := `SELECT id::text FROM marketplace_assets WHERE current_scope=$1 AND status='active' AND ($2='' OR kind=$2)`
	args := []any{filter.Scope, string(filter.Kind)}
	switch filter.Scope {
	case assetlibrary.ScopeWorkspace:
		query += ` AND maintenance_workspace_id=$3`
		args = append(args, filter.WorkspaceID)
	}
	rows, err := f.pool.Query(f.t.Context(), query+` ORDER BY updated_at DESC,id`, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			f.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

// expectShapes 固定 Get 与 List 共有的形状：没有草稿时为 nil，没有 Release 或维护者时为空切片，Release 按发布时间排序，维护者按 ID 排序。
func (f *listFixture) expectShapes(t *testing.T) {
	t.Helper()
	listed, err := f.repository.List(t.Context(), assetlibrary.ListFilter{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: f.workspace})
	if err != nil || len(listed) != 4 {
		t.Fatalf("workspace list = %#v, %v", listed, err)
	}
	for _, value := range listed {
		switch value.Name {
		case "workspace-draft-only":
			if value.Draft == nil || value.Releases == nil || len(value.Releases) != 0 || value.MaintainerUserIDs == nil || len(value.MaintainerUserIDs) != 0 {
				t.Fatalf("draft-only asset = %#v", value)
			}
		case "workspace-released":
			versions := []string{}
			for _, release := range value.Releases {
				versions = append(versions, release.Version)
			}
			// 维护者的顺序由数据库排序规则决定，这里只检查成员；顺序由逐个 Get 的对照保证。
			maintainers := slices.Sorted(slices.Values(value.MaintainerUserIDs))
			if !reflect.DeepEqual(versions, []string{"1.0.0", "1.1.0", "1.2.0"}) || !reflect.DeepEqual(maintainers, slices.Sorted(slices.Values([]string{f.author, f.other}))) || !strings.Contains(string(value.Draft.Content), "workspace-released") {
				t.Fatalf("released asset = %#v", value)
			}
		}
	}
}

// Get 接受 Postgres 认可的任意 UUID 写法，Release 和维护者与小写写法的结果相同。
func TestPostgresGetAcceptsUppercaseID(t *testing.T) {
	f := newListFixture(t)
	created := f.add(assetlibrary.KindSkill, assetlibrary.ScopePublic, "upper-id", 2, []string{f.other})
	lower, err := f.repository.Get(t.Context(), created.ID)
	if err != nil || len(lower.Releases) != 2 || len(lower.MaintainerUserIDs) != 1 {
		t.Fatalf("lower = %#v, %v", lower, err)
	}
	upper, err := f.repository.Get(t.Context(), strings.ToUpper(created.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(upper, lower) {
		t.Fatalf("uppercase get differs\n got: %#v\nwant: %#v", upper, lower)
	}
}
