package cowork

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 编排列表、暂停和删除都经过 Lifecycle，所以启动时必须接上 Postgres 存储。
func TestConfigureCoworkWiresTheFlowLifecycleStore(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	service, err := Configure(t.Context(), pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if service.Lifecycle == nil {
		t.Fatal("flow lifecycle store is not configured")
	}
}
