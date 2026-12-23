package environmentconfig_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// usageFixture 用真实的 Cowork 表结构准备数据，验证仓库中的使用方查询与准入规则一致。
type usageFixture struct {
	t     *testing.T
	store agentsservice.PostgresStore
	repo  *environmentconfig.PostgresRepository
}

func newUsageFixture(t *testing.T, withCowork bool) usageFixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := agentsservice.PostgresStore{Pool: pool}
	if withCowork {
		if err = store.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	repo, err := environmentconfig.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	return usageFixture{t: t, store: store, repo: repo}
}

// definition 返回两个节点的流程：first 沿用默认环境，second 使用 nodeEnvironment。
func usageDefinition(id, defaultEnvironment, nodeEnvironment string, revision uint64) automation.Definition {
	node := automation.Node{ID: "first", Name: "First", Prompt: "Return JSON", Model: "gateway::model", ModelMode: "fixed", Timeout: "1m", Retries: "0"}
	second := node
	second.ID, second.Name, second.EnvironmentID = "second", "Second", nodeEnvironment
	return automation.Definition{ID: id, WorkspaceID: "w", Name: "Flow " + id, Revision: revision, ExecutionClass: "job", Activation: "manual", EnvironmentID: defaultEnvironment, Graph: automation.Graph{WorkNodes: []automation.Node{node, second}}}
}

func (f usageFixture) save(def automation.Definition) {
	f.t.Helper()
	if _, err := f.store.SaveDefinition(f.t.Context(), def, def.Revision-1); err != nil {
		f.t.Fatal(err)
	}
}

func (f usageFixture) publish(def automation.Definition) {
	f.t.Helper()
	frozen, err := automation.Freeze(def, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err = f.store.Publish(f.t.Context(), frozen); err != nil {
		f.t.Fatal(err)
	}
}

func (f usageFixture) exec(sql string) {
	f.t.Helper()
	if _, err := f.store.Pool.Exec(f.t.Context(), sql); err != nil {
		f.t.Fatal(err)
	}
}

func TestPostgresEnvironmentUsersFindsFlows(t *testing.T) {
	f := newUsageFixture(t, true)
	f.save(usageDefinition("by-default", "env-a", "", 1))
	f.save(usageDefinition("by-node", "env-b", "env-a", 1))
	f.save(usageDefinition("unrelated", "env-b", "", 1))
	f.save(usageDefinition("deleted", "env-a", "", 1))
	f.exec(`UPDATE cowork_dag_definitions SET deleted_at=now() WHERE id='deleted'`)
	// published 的已发布 revision 使用 env-a，草稿已经改为 env-b。
	f.save(usageDefinition("published", "env-a", "", 1))
	f.publish(usageDefinition("published", "env-a", "", 1))
	f.save(usageDefinition("published", "env-b", "", 2))
	// legacy 的 revision 没有默认环境，准入沿用草稿行的 env-a。
	f.save(usageDefinition("legacy", "", "env-c", 1))
	f.publish(usageDefinition("legacy", "", "env-c", 1))
	f.save(usageDefinition("legacy", "env-a", "env-c", 2))

	f.expectFlowRows([]string{"env-a"}, "by-default", "by-node", "legacy", "published")

	users, err := f.repo.EnvironmentUsers(t.Context(), "w", "env-a")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"by-default": {"first", "second"}, "by-node": {"second"}, "legacy": {"first"}, "published": {"first", "second"}}
	if len(users) != len(want) {
		t.Fatalf("users = %#v", users)
	}
	for _, user := range users {
		if user.Kind != environmentconfig.UserKindFlow || user.Name != "Flow "+user.ID || !slices.Equal(user.StepIDs, want[user.ID]) {
			t.Fatalf("unexpected user %#v", user)
		}
	}
	if users, err = f.repo.EnvironmentUsers(t.Context(), "other", "env-a"); err != nil || len(users) != 0 {
		t.Fatalf("another workspace must not see the flows: %#v %v", users, err)
	}

	// 已退役的助手表中的绑定不再算作使用方。
	f.exec(`CREATE TABLE bot_identities(id text PRIMARY KEY,workspace_id text NOT NULL,name text NOT NULL,environment_id text NULL);
 INSERT INTO bot_identities VALUES('acw-1','w','Helper','env-c')`)
	users, err = f.repo.EnvironmentUsers(t.Context(), "w", "env-c")
	if err != nil || len(users) != 1 {
		t.Fatalf("env-c users = %#v %v", users, err)
	}
	if users[0].ID != "legacy" || !slices.Equal(users[0].StepIDs, []string{"second"}) {
		t.Fatalf("env-c flow = %#v", users[0])
	}
	f.expectBatchMatches("w", "env-a", "env-b", "env-c")
}

// expectFlowRows 直接执行流程查询：只返回引用这些环境的流程，并且不返回节点提示词等无关字段。
func (f usageFixture) expectFlowRows(environmentIDs []string, wantIDs ...string) {
	f.t.Helper()
	rows, err := f.store.Pool.Query(f.t.Context(), environmentconfig.EnvironmentFlowsSQL, "w", environmentIDs)
	if err != nil {
		f.t.Fatal(err)
	}
	ids := []string{}
	var id, draft, published string
	if _, err = pgx.ForEachRow(rows, []any{&id, &draft, &published}, func() error {
		if strings.Contains(draft+published, "Return JSON") {
			f.t.Fatalf("flow %s returned unused fields: %s %s", id, draft, published)
		}
		ids = append(ids, id)
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	if !slices.Equal(ids, wantIDs) {
		f.t.Fatalf("flow rows = %v, want %v", ids, wantIDs)
	}
}

// expectBatchMatches 检查工作区批量查询与逐个环境查询的结果相同，并且没有多出的环境。
func (f usageFixture) expectBatchMatches(workspace string, environmentIDs ...string) {
	f.t.Helper()
	batch, err := f.repo.WorkspaceEnvironmentUsers(f.t.Context(), workspace, append([]string{"env-unused"}, environmentIDs...))
	if err != nil {
		f.t.Fatal(err)
	}
	if len(batch) != len(environmentIDs) {
		f.t.Fatalf("batch environments = %v, want %v", slices.Collect(maps.Keys(batch)), environmentIDs)
	}
	for _, environmentID := range environmentIDs {
		single, err := f.repo.EnvironmentUsers(f.t.Context(), workspace, environmentID)
		if err != nil {
			f.t.Fatal(err)
		}
		if !reflect.DeepEqual(batch[environmentID], single) {
			f.t.Fatalf("%s: batch = %#v, single = %#v", environmentID, batch[environmentID], single)
		}
	}
}

func TestPostgresListPlatformValuesInSkipsArtifactValues(t *testing.T) {
	f := newUsageFixture(t, false)
	if err := f.repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, v := range []environmentconfig.SecretValue{
		{EnvironmentID: "default", Key: "TOKEN"},
		{EnvironmentID: "default", Key: "ENDPOINT", ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: "mcp"},
	} {
		v.Ciphertext, v.KeyVersion, v.Revision, v.UpdatedBy, v.UpdatedAt = "sealed", "v1", 1, "test", time.Now().UTC()
		if _, err := f.repo.SaveValue(t.Context(), v, 0); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := f.repo.ListPlatformValuesIn(t.Context(), []string{"default", "missing"})
	if err != nil || len(rows) != 1 || rows[0].EnvironmentID != "default" || rows[0].Key != "TOKEN" {
		t.Fatalf("batched platform values must skip artifact values: %#v, %v", rows, err)
	}
}

// 没有 Cowork 表时（例如只部署环境配置），环境没有使用方，删除保持原来的行为。
func TestPostgresEnvironmentUsersWithoutCoworkTables(t *testing.T) {
	f := newUsageFixture(t, false)
	users, err := f.repo.EnvironmentUsers(t.Context(), "w", "env-a")
	if err != nil || len(users) != 0 {
		t.Fatalf("users without Cowork tables = %#v %v", users, err)
	}
	f.expectBatchMatches("w")
}
