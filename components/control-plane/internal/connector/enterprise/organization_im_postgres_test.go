package enterpriseconnector_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func newIMPostgresRepository(t *testing.T) (*enterpriseconnector.PostgresRepository, *pgxpool.Pool, string) {
	t.Helper()
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := enterpriseconnector.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return repository, pool, dsn
}

func TestPostgresOrganizationIMGenerationNeverReused(t *testing.T) {
	repository, _, _ := newIMPostgresRepository(t)
	assertOrganizationIMGenerationRoundTrip(t, repository)
}

func TestPostgresOrganizationIMGenerationConcurrentSaves(t *testing.T) {
	repository, _, _ := newIMPostgresRepository(t)
	assertOrganizationIMGenerationConcurrent(t, repository)
}

// 迁移每次启动都会重放：回填只对没有代次行的存量组织生效，绝不能覆盖已递增的代次。
func TestPostgresOrganizationIMMigrationBackfillIsIdempotent(t *testing.T) {
	repository, pool, _ := newIMPostgresRepository(t)
	ctx := t.Context()
	// 模拟 007 之前写入的存量：策略与配置存在，但没有代次行。
	if _, err := pool.Exec(ctx, `INSERT INTO enterprise_connector.provider_configs(organization_id,id,name,region,app_id,external_tenant_id,public_base_url,login_enabled,content_enabled,auto_provision,revision,updated_by,updated_at) VALUES ($1,'slack','Slack','global','A-ORG','  T-A ','https://fusion.example',true,false,false,1,'legacy',now())`, enterpriseconnector.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO enterprise_connector.provider_config_secrets(organization_id,provider_id,ciphertext,key_version,secret_revision,updated_at) VALUES ($1,'slack','c','v1',1,now())`, enterpriseconnector.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO enterprise_connector.organization_im_policies(organization_id,active_provider,revision,updated_by,updated_at) VALUES ($1,'slack',1,'legacy',now())`, enterpriseconnector.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM enterprise_connector.organization_im_generations`); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot, err := repository.GetOrganizationIMSnapshot(ctx, enterpriseconnector.DefaultOrganizationID)
	if err != nil || snapshot.Generation != 1 || snapshot.Policy == nil || snapshot.ActiveConfig == nil {
		t.Fatalf("backfilled snapshot = %#v, %v", snapshot, err)
	}
	// 回填键必须与 Go 侧一致：再次保存同一范围（trim 后相同）不能递增。
	record := *snapshot.ActiveConfig
	record.Config.Name = "Slack renamed"
	if _, err = repository.SaveProviderConfig(ctx, record, nil, record.Config.Revision); err != nil {
		t.Fatal(err)
	}
	if after, snapErr := repository.GetOrganizationIMSnapshot(ctx, enterpriseconnector.DefaultOrganizationID); snapErr != nil || after.Generation != 1 {
		t.Fatalf("rename after backfill = %#v, %v", after, snapErr)
	}
	record.Config.ExternalTenantID = "T-B"
	if _, err = repository.SaveProviderConfig(ctx, record, nil, 2); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = repository.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if after, snapErr := repository.GetOrganizationIMSnapshot(ctx, enterpriseconnector.DefaultOrganizationID); snapErr != nil || after.Generation != 2 {
		t.Fatalf("generation after replayed migrations = %#v, %v", after, snapErr)
	}
}

// 重启后（新连接池、新仓储、重放迁移）代次、停用意图与策略 revision 必须保持。
func TestPostgresOrganizationIMStatePersistsAcrossRestart(t *testing.T) {
	repository, pool, dsn := newIMPostgresRepository(t)
	service := newIMTestService(t, repository, nil)
	activateSlack(t, service, "T-A")
	before := mustSnapshotIM(t, repository)
	if before.Generation != 1 || before.Policy == nil || before.Policy.ActiveProvider != "slack" {
		t.Fatalf("before restart = %#v", before)
	}
	pool.Close()

	restartedPool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restartedPool.Close)
	restarted, err := enterpriseconnector.NewPostgresRepository(restartedPool)
	if err != nil {
		t.Fatal(err)
	}
	if err = restarted.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	after := mustSnapshotIM(t, restarted)
	if after.Generation != before.Generation || after.Policy == nil || after.Policy.ActiveProvider != before.Policy.ActiveProvider {
		t.Fatalf("after restart = %#v, want %#v", after, before)
	}
}
