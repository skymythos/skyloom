package application

import (
	"context"
	"slices"
	"testing"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestOpenTrackerConnectorStoreRequiresIdentityMigrationFirst 固定迁移顺序：
// tracker_credentials.user_id 引用 users，identity 未迁移时 tracker 迁移必须
// 以 startupFailure 失败；identity 迁移后重试（含重复调用）成功且注册服务。
func TestOpenTrackerConnectorStoreRequiresIdentityMigrationFirst(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	opener := &infraOpener{keyProvider: testKeyProvider(t), migrate: migrateForStartup, stores: infra{postgresPool: pool}}
	requireStartupFailure(t, opener.openTrackerConnectorStore(), 1, "migrate PostgreSQL tracker connector store")
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = opener.openTrackerConnectorStore(); err != nil {
			t.Fatal(err)
		}
	}
	if opener.stores.trackerRegistry == nil {
		t.Fatal("tracker connector service was not registered")
	}
}

// TestSeedTrackerConnectorDefaultsKeepsAdminRevision 验证启动 seed 默认禁用，
// 管理员启用后成员可见；重复启动不覆盖管理员的配置、启停状态与 revision。
func TestSeedTrackerConnectorDefaultsKeepsAdminRevision(t *testing.T) {
	t.Parallel()
	pool, _, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	opener := &infraOpener{keyProvider: testKeyProvider(t), migrate: migrateForStartup, stores: infra{postgresPool: pool}}
	if err = opener.openTrackerConnectorStore(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = seedTrackerConnectorDefaults(opener.stores.trackerRegistry); err != nil {
			t.Fatal(err)
		}
	}
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "member"})
	if available, err := opener.stores.trackerRegistry.ListAvailable(member); err != nil || len(available) != 0 {
		t.Fatalf("disabled default is available: %#v, %v", available, err)
	}
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	connectors, err := opener.stores.trackerRegistry.ListAdmin(admin)
	if err != nil || len(connectors) != 1 {
		t.Fatalf("ListAdmin() = %#v, %v", connectors, err)
	}
	linear := connectors[0]
	if linear.ID != "linear" || linear.Name != "Linear" || linear.Provider != trackerconnector.ProviderLinear || linear.BaseURL != "https://linear.app" || linear.APIBaseURL != "https://api.linear.app/graphql" || linear.Enabled || linear.Revision != 1 {
		t.Fatalf("seeded connector = %#v", linear)
	}
	for _, enabled := range []bool{true, false} {
		linear.Name, linear.BaseURL, linear.Enabled = "Company Linear", "https://linear.example", enabled
		saved, err := opener.stores.trackerRegistry.Save(admin, trackerconnector.SaveRequest{Connector: linear, ExpectedRevision: linear.Revision})
		if err != nil || saved.Revision != linear.Revision+1 {
			t.Fatalf("Save() = %#v, %v", saved, err)
		}
		if err = seedTrackerConnectorDefaults(opener.stores.trackerRegistry); err != nil {
			t.Fatal(err)
		}
		connectors, err = opener.stores.trackerRegistry.ListAdmin(admin)
		if err != nil || len(connectors) != 1 || connectors[0] != saved {
			t.Fatalf("admin definition was overwritten: %#v, %v", connectors, err)
		}
		var expected []trackerconnector.AvailableConnector
		if enabled {
			expected = []trackerconnector.AvailableConnector{trackerconnector.AvailableConnector(saved)}
		}
		available, err := opener.stores.trackerRegistry.ListAvailable(member)
		if err != nil || !slices.Equal(available, expected) {
			t.Fatalf("availability after enabled=%t: %#v, %v", enabled, available, err)
		}
		linear = saved
	}
}
