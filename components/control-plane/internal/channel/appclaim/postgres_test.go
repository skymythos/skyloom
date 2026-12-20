package appclaim

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func claimDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	// 只保留触发器依赖的连接合同；两个生产仓储的原有 PG 套件另外验证完整迁移。
	if _, err = pool.Exec(t.Context(), `
CREATE TABLE im_bot_connections (id text PRIMARY KEY, provider text NOT NULL, app_id text NOT NULL, enabled boolean NOT NULL DEFAULT true);
CREATE TABLE role_im_connections (id text PRIMARY KEY, provider_family text NOT NULL, app_id text NOT NULL, management_state text NOT NULL DEFAULT 'enabled');`); err != nil {
		t.Fatal(err)
	}
	return pool
}

func mustExec(t *testing.T, pool *pgxpool.Pool, query string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func assertOccupied(t *testing.T, err error) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23505" || pg.ConstraintName != "im_application_claims_pkey" {
		t.Fatalf("expected application occupancy conflict: %v", err)
	}
}

func TestPostgresNewAndLegacyWritersShareAtomicClaim(t *testing.T) {
	pool := claimDatabase(t)
	if err := Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 12; i++ {
		wg.Go(func() {
			<-start
			query := `INSERT INTO im_bot_connections(id,provider,app_id) VALUES($1,'lark','shared-app')`
			if i%2 == 0 {
				query = `INSERT INTO role_im_connections(id,provider_family,app_id) VALUES($1,'feishu','shared-app')`
			}
			_, err := pool.Exec(t.Context(), query, fmt.Sprintf("connection-%d", i))
			if err == nil {
				accepted.Add(1)
			} else {
				assertOccupied(t, err)
			}
		})
	}
	close(start)
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("accepted %d competing bindings", accepted.Load())
	}
	var connections, claims int
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM im_bot_connections) + (SELECT count(*) FROM role_im_connections), (SELECT count(*) FROM im_application_claims)`).Scan(&connections, &claims); err != nil {
		t.Fatal(err)
	}
	if connections != 1 || claims != 1 {
		t.Fatalf("connection/claim atomicity: %d/%d", connections, claims)
	}
	if err := Migrate(t.Context(), pool); err != nil {
		t.Fatalf("migration replay: %v", err)
	}
}

func TestPostgresUpgradePreservesClaimsAndEnforcesNewProviderUniqueness(t *testing.T) {
	pool := claimDatabase(t)
	if err := Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `ALTER TABLE im_application_claims DROP CONSTRAINT im_application_claims_provider_family_check`)
	mustExec(t, pool, `ALTER TABLE im_application_claims ADD CONSTRAINT im_application_claims_provider_family_check CHECK (provider_family IN ('lark','slack'))`)
	mustExec(t, pool, `INSERT INTO im_bot_connections(id,provider,app_id) VALUES('legacy','lark','existing')`)
	if err := Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	_, err := pool.Exec(t.Context(), `INSERT INTO role_im_connections(id,provider_family,app_id) VALUES('conflict','lark','existing')`)
	assertOccupied(t, err)
	for _, provider := range []string{"wecom", "dingtalk"} {
		mustExec(t, pool, `INSERT INTO role_im_connections(id,provider_family,app_id) VALUES($1,$2,'app')`, provider, provider)
		_, err := pool.Exec(t.Context(), `INSERT INTO role_im_connections(id,provider_family,app_id) VALUES($1,$2,'app')`, provider+"-duplicate", provider)
		assertOccupied(t, err)
	}
	if err := Migrate(t.Context(), pool); err != nil {
		t.Fatalf("migration replay: %v", err)
	}
}

func TestPostgresDisabledAndRetiringHoldClaimUntilExplicitRelease(t *testing.T) {
	pool := claimDatabase(t)
	if err := Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `INSERT INTO role_im_connections(id,provider_family,app_id) VALUES('role','lark','app')`)
	for _, state := range []string{"enabled", "disabled", "retiring"} {
		mustExec(t, pool, `UPDATE role_im_connections SET management_state=$1 WHERE id='role'`, state)
		_, err := pool.Exec(t.Context(), `INSERT INTO im_bot_connections(id,provider,app_id) VALUES('legacy','lark','app')`)
		assertOccupied(t, err)
	}
	mustExec(t, pool, `UPDATE role_im_connections SET management_state='revoked' WHERE id='role'`)
	mustExec(t, pool, `INSERT INTO im_bot_connections(id,provider,app_id,enabled) VALUES('legacy','lark','app',false)`)
	_, err := pool.Exec(t.Context(), `UPDATE role_im_connections SET management_state='enabled' WHERE id='role'`)
	assertOccupied(t, err)
	mustExec(t, pool, `DELETE FROM im_bot_connections WHERE id='legacy'`)
	mustExec(t, pool, `UPDATE role_im_connections SET management_state='enabled' WHERE id='role'`)
}

func TestPostgresFailedReplacementPreservesOldClaimAndIgnoredInsertCannotLeakClaim(t *testing.T) {
	pool := claimDatabase(t)
	if err := Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `INSERT INTO im_bot_connections(id,provider,app_id) VALUES('legacy','lark','old')`)
	mustExec(t, pool, `INSERT INTO role_im_connections(id,provider_family,app_id) VALUES('role','lark','new')`)
	_, err := pool.Exec(t.Context(), `UPDATE im_bot_connections SET app_id='new' WHERE id='legacy'`)
	assertOccupied(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO role_im_connections(id,provider_family,app_id) VALUES('another-role','lark','old')`)
	assertOccupied(t, err)
	mustExec(t, pool, `INSERT INTO im_bot_connections(id,provider,app_id) VALUES('legacy','lark','not-written') ON CONFLICT DO NOTHING`)
	mustExec(t, pool, `INSERT INTO role_im_connections(id,provider_family,app_id) VALUES('another-role','lark','not-written')`)
}

func TestPostgresMigrationRejectsExistingDuplicatesWithoutChangingConnections(t *testing.T) {
	pool := claimDatabase(t)
	mustExec(t, pool, `INSERT INTO im_bot_connections(id,provider,app_id,enabled) VALUES('legacy','lark','app',false)`)
	mustExec(t, pool, `INSERT INTO role_im_connections(id,provider_family,app_id) VALUES('role','lark','app')`)
	assertOccupied(t, Migrate(t.Context(), pool))
	var before int
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM im_bot_connections WHERE NOT enabled) + (SELECT count(*) FROM role_im_connections WHERE management_state='enabled')`).Scan(&before); err != nil || before != 2 {
		t.Fatalf("migration modified conflicting records: %d, %v", before, err)
	}
	// 管理员显式解除旧记录后才允许迁移；回填保护立即阻止旧写入重新抢占。
	mustExec(t, pool, `DELETE FROM im_bot_connections WHERE id='legacy'`)
	if err := Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	_, err := pool.Exec(t.Context(), `INSERT INTO im_bot_connections(id,provider,app_id) VALUES('legacy','lark','app')`)
	assertOccupied(t, err)
}
