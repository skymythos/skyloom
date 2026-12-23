package notification

import (
	"strconv"
	"testing"
)

func roleVersion(t *testing.T, service *Service) uint64 {
	t.Helper()
	value := readSnapshot(t, service, scopeA)
	version, err := strconv.ParseUint(value.Versions["chat.roles"], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return version
}

// 本地 baseline 不能补齐 CP 自动协作表缺口；三个权威表与 trigger 全在才允许动态提升。
// role_agent_* 是生产 LocalRepository 未读取的旧 PG 副本，不参与此门槛。
func TestPostgresRoleProducerReadinessRequiresAllSources(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{})
	sub, err := service.Subscribe(t.Context(), scopeA)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err = service.SetScopeModes(scopeA, map[string]string{"chat.roles": "notification"}); err != nil {
		t.Fatal(err)
	}
	if got := readSnapshot(t, service, scopeA); got.Modes["chat.roles"] != "legacy" {
		t.Fatal("missing PG producer promoted", got)
	}
	execSQL(t, pool, `CREATE TABLE collaboration_roots(id text PRIMARY KEY,owner_user_id text,workspace_id text,state text,revision bigint,authority_checked_at timestamptz)`)
	if err = Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if got := readSnapshot(t, service, scopeA); got.Modes["chat.roles"] != "legacy" {
		t.Fatal("partial PG producers promoted", got)
	}
	execSQL(t, pool, `CREATE TABLE collaboration_delegations(id text PRIMARY KEY,root_id text REFERENCES collaboration_roots(id) ON DELETE CASCADE,state text,last_error text,updated_at timestamptz);
	CREATE TABLE collaboration_outbox(id bigserial PRIMARY KEY,root_id text,event_type text,delegation_id text,created_at timestamptz,attempts integer)`)
	if err = Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if got := readSnapshot(t, service, scopeA); got.Modes["chat.roles"] != "notification" {
		t.Fatal("complete PG producers not promoted", got)
	}
	if err = service.SetTopicEnabled(t.Context(), "chat.roles", false); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if got := readSnapshot(t, service, scopeA); got.Modes["chat.roles"] != "legacy" {
		t.Fatal("migration overwrote operator revocation", got)
	}
}

// 自动协作 roots/delegations/outbox 的创建、后台 UPDATE 和删除按根 owner 隔离。
// root 删除前捕获 owner，子表级联删除仍能失效；回滚与 outbox delivery 心跳不发布 UI 版本。
func TestPostgresRoleRunSourcesTransactionAndCascade(t *testing.T) {
	pool := notificationPool(t)
	execSQL(t, pool, `CREATE TABLE collaboration_roots(id text PRIMARY KEY,owner_user_id text,workspace_id text,state text,revision bigint,authority_checked_at timestamptz);
	CREATE TABLE collaboration_delegations(id text PRIMARY KEY,root_id text REFERENCES collaboration_roots(id) ON DELETE CASCADE,state text,last_error text,updated_at timestamptz);
	CREATE TABLE collaboration_outbox(id bigserial PRIMARY KEY,root_id text,event_type text,delegation_id text,created_at timestamptz,attempts integer)`)
	if err := Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	service := serviceFor(t, pool, Options{})
	execSQL(t, pool, `INSERT INTO collaboration_roots VALUES('r1',$1,'w1','active',1,now())`, userA)
	execSQL(t, pool, `INSERT INTO collaboration_roots VALUES('other',$1,'w1','active',1,now())`, userB)
	execSQL(t, pool, `INSERT INTO collaboration_delegations VALUES('d1','r1','admitted','',now());
	INSERT INTO collaboration_outbox(root_id,event_type,delegation_id,created_at,attempts) VALUES('r1','created','d1',now(),0)`)
	if got := roleVersion(t, service); got != 3 {
		t.Fatal("wrong owner scope or missed source", got)
	}
	for index, query := range []string{
		`UPDATE collaboration_roots SET state='cancelling',revision=2 WHERE id='r1'`,
		`UPDATE collaboration_delegations SET state='waiting_input',updated_at=now() WHERE id='d1'`,
		`UPDATE collaboration_outbox SET event_type='waiting_input' WHERE root_id='r1'`,
	} {
		execSQL(t, pool, query)
		if got := roleVersion(t, service); got != uint64(4+index) {
			t.Fatal("background update omitted", got)
		}
	}
	execSQL(t, pool, `UPDATE collaboration_roots SET authority_checked_at=now() WHERE id='r1';
	UPDATE collaboration_outbox SET attempts=attempts+1 WHERE root_id='r1'`)
	if got := roleVersion(t, service); got != 6 {
		t.Fatal("heartbeat changed topic", got)
	}
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(t.Context(), `DELETE FROM collaboration_delegations WHERE id='d1'`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := roleVersion(t, service); got != 6 {
		t.Fatal("rollback changed topic", got)
	}
	execSQL(t, pool, `DELETE FROM collaboration_outbox WHERE root_id='r1'`)
	if got := roleVersion(t, service); got != 7 {
		t.Fatal("outbox delete omitted", got)
	}
	execSQL(t, pool, `DELETE FROM collaboration_roots WHERE id='r1'`)
	if got := roleVersion(t, service); got < 8 {
		t.Fatal("root cascade lost owner", got)
	}
	var children int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM collaboration_delegations WHERE root_id='r1'`).Scan(&children); err != nil || children != 0 {
		t.Fatalf("cascade failed: children=%d err=%v", children, err)
	}
}
