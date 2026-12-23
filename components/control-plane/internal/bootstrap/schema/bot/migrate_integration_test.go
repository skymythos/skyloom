package botschema

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestMigrateUpgradesLegacyStoresAndRetiresTheAssistant(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, path := range legacyMigrations {
		body, err := migrations.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), string(body)); err != nil {
			t.Fatalf("legacy %s: %v", path, err)
		}
	}
	stamp := time.Now().UnixNano()
	userID := fmt.Sprintf("00000000-0000-4000-8000-%012x", stamp&0xffffffffffff)
	workspaceID := fmt.Sprintf("bot-upgrade-%d", stamp)
	botID, memoryID, routineID := "acw-"+workspaceID, "acm-"+workspaceID, "acr-"+workspaceID
	serviceUserID := fmt.Sprintf("00000000-0000-4000-9000-%012x", stamp&0xffffffffffff)
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Bot owner','active','test',now(),now())`, []any{userID, userID + "@example.test"}},
		{`INSERT INTO users(id,email,display_name,status,password_hash,kind,created_at,updated_at) VALUES($1,$2,'Bot service','active','',  'service',now(),now())`, []any{serviceUserID, serviceUserID + "@service.invalid"}},
		{`INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$1,false,now(),now(),'00000000-0000-4000-8000-000000000001')`, []any{workspaceID}},
		{`INSERT INTO agent_coworks(id,workspace_id,name,agent_bot_id,service_user_id,revision,created_by,updated_by,created_at,updated_at) VALUES($1,$2,'Saved bot','assistant',$3,7,$4,$4,now(),now())`, []any{botID, workspaceID, serviceUserID, userID}},
		{`INSERT INTO agent_cowork_memories(id,workspace_id,agent_cowork_id,scope,provider,external_chat_id,text,text_digest,created_via,revision,created_by,updated_by,created_at,updated_at) VALUES($1,$2,$3,'group','lark','chat-1','记住范围','digest-1','console',3,$4,$4,now(),now())`, []any{memoryID, workspaceID, botID, userID}},
		{`INSERT INTO agent_cowork_routines(id,workspace_id,agent_cowork_id,name,cron,timezone,definition_id,external_chat_id,revision,created_by,updated_by,created_at,updated_at) VALUES($1,$2,$3,'report','0 9 * * *','UTC','flow-1','chat-1',5,$4,$4,now(),now())`, []any{routineID, workspaceID, botID, userID}},
		{`INSERT INTO agent_cowork_workspace_policies(workspace_id,enforce_chat_allowlist,revision,updated_by,updated_at) VALUES($1,true,2,$2,now())`, []any{workspaceID, userID}},
		{`INSERT INTO agent_cowork_chat_allowlist(workspace_id,provider,external_chat_id,created_by,created_at) VALUES($1,'lark','chat-1',$2,now())`, []any{workspaceID, userID}},
	} {
		if _, err := pool.Exec(t.Context(), statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	for attempt := range 2 {
		if err := Migrate(t.Context(), pool); err != nil {
			t.Fatalf("upgrade attempt %d: %v", attempt, err)
		}
	}
	// 助手的服务用户被停用，人类用户不变；助手表和记忆表被删除。
	var serviceStatus, humanStatus string
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT status FROM users WHERE id=$1),(SELECT status FROM users WHERE id=$2)`, serviceUserID, userID).Scan(&serviceStatus, &humanStatus); err != nil || serviceStatus != "deactivated" || humanStatus != "active" {
		t.Fatalf("service=%q human=%q err=%v", serviceStatus, humanStatus, err)
	}
	var retired bool
	if err := pool.QueryRow(t.Context(), `SELECT to_regclass('bot_identities') IS NULL AND to_regclass('bot_memories') IS NULL`).Scan(&retired); err != nil || !retired {
		t.Fatalf("the assistant tables remain: %t %v", retired, err)
	}
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_bot_schema_versions WHERE version IN (2,3) AND to_regclass('agent_routines') IS NULL`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("the retired routine table is still present: count=%d err=%v", count, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM bot_chat_allowlist WHERE workspace_id=$1 AND provider='lark' AND external_chat_id='chat-1'`, workspaceID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("allowlist count=%d err=%v", count, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM bot_workspace_policies WHERE workspace_id=$1 AND enforce_chat_allowlist AND revision=2`, workspaceID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("policy count=%d err=%v", count, err)
	}
	var oldTablePresent bool
	if err := pool.QueryRow(t.Context(), `SELECT to_regclass('agent_coworks') IS NOT NULL OR to_regclass('agent_cowork_memories') IS NOT NULL OR to_regclass('agent_cowork_routines') IS NOT NULL`).Scan(&oldTablePresent); err != nil || oldTablePresent {
		t.Fatalf("legacy tables present=%t err=%v", oldTablePresent, err)
	}
}

func TestMigrateFreshDatabaseIsRepeatable(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := identity.NewPostgresRepository(pool).Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	for attempt := range 2 {
		if err := Migrate(t.Context(), pool); err != nil {
			t.Fatalf("fresh migration attempt %d: %v", attempt, err)
		}
	}
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_bot_schema_versions WHERE version=1`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("schema version count=%d err=%v", count, err)
	}
}

func TestMigrateRollsBackPartialRenameAndSerializesStarts(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, path := range legacyMigrations {
		body, err := migrations.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(t.Context(), string(body)); err != nil {
			t.Fatal(err)
		}
	}
	// 第二次 rename 发生碰撞，第一次父表 rename 也必须回滚。
	if _, err = pool.Exec(t.Context(), `CREATE TABLE bot_memories (marker integer)`); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(t.Context(), pool); err == nil {
		t.Fatal("expected conflicting child table")
	}
	var intact bool
	if err = pool.QueryRow(t.Context(), `SELECT to_regclass('agent_coworks') IS NOT NULL AND to_regclass('bot_identities') IS NULL AND to_regclass('agent_cowork_memories') IS NOT NULL AND to_regclass('fusion_bot_schema_versions') IS NULL`).Scan(&intact); err != nil || !intact {
		t.Fatalf("partial migration escaped transaction: %v %v", intact, err)
	}
	if _, err = pool.Exec(t.Context(), `DROP TABLE bot_memories`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := Migrate(t.Context(), pool); err != nil {
				t.Errorf("concurrent startup: %v", err)
			}
		})
	}
	wg.Wait()
	var count int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_bot_schema_versions WHERE version=1`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("ledger=%d %v", count, err)
	}
}

// 已经升级到版本 1 的数据库仍有例行任务表和数据。版本 2 删除这张表，并且只执行一次。
func TestMigrateRetiresRoutinesOfAVersionOneDatabase(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	// 用版本 1 的迁移建立旧库，再去掉后续版本的记录，模拟升级前的状态。
	if err = Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `DELETE FROM fusion_bot_schema_versions WHERE version > 1;
CREATE TABLE agent_routines (id text PRIMARY KEY, marker integer);
INSERT INTO agent_routines VALUES ('acr-1', 1)`); err != nil {
		t.Fatal(err)
	}
	for attempt := range 2 {
		if err = Migrate(t.Context(), pool); err != nil {
			t.Fatalf("upgrade attempt %d: %v", attempt, err)
		}
	}
	var gone bool
	var versions int
	if err = pool.QueryRow(t.Context(), `SELECT to_regclass('agent_routines') IS NULL, (SELECT count(*) FROM fusion_bot_schema_versions WHERE version=2)`).Scan(&gone, &versions); err != nil || !gone || versions != 1 {
		t.Fatalf("routine table gone=%t version rows=%d err=%v", gone, versions, err)
	}
	if err = pool.QueryRow(t.Context(), `SELECT to_regclass('bot_chat_allowlist') IS NOT NULL AND to_regclass('bot_workspace_policies') IS NOT NULL`).Scan(&gone); err != nil || !gone {
		t.Fatalf("the chat allowlist tables must stay: %t %v", gone, err)
	}
}
