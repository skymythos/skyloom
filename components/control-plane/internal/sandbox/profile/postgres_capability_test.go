package environmentconfig

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 能力清单不是数组时迁移失败；数据库不可用时 Migrate 和能力迁移都返回错误。
func TestCapabilityMigrationReportsFailures(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	repo := &PostgresRepository{pool}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO environment_config_environments (id,name,description,capabilities,revision,created_by,updated_by,created_at,updated_at) VALUES ('broken','b','','{"kind":"skill"}'::jsonb,1,'u','u',now(),now())`); err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err == nil {
		t.Fatal("object capability list accepted")
	}
	pool.Close()
	if err = repo.Migrate(t.Context()); err == nil {
		t.Fatal("closed pool accepted")
	}
	if err = repo.migrateCapabilityRefs(t.Context()); err == nil {
		t.Fatal("closed pool accepted")
	}
}
