package notification

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	serverless "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/function"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

const userA = "00000000-0000-4000-8000-000000000201"
const userB = "00000000-0000-4000-8000-000000000202"

var scopeA = Scope{UserID: userA, WorkspaceID: "w1"}

func notificationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	function, err := serverless.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, migrate := range []func(context.Context) error{
		identity.NewPostgresRepository(pool).Migrate,
		development.NewPostgresRepository(pool).Migrate,
		function.Migrate,
	} {
		if err = migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	execSQL(t, pool, `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at)
	VALUES('`+userA+`','a@example.test','A','active','test',now(),now()),('`+userB+`','b@example.test','B','active','test',now(),now());
	INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id,region,status,revision)
	VALUES('w1','One',false,now(),now(),'00000000-0000-4000-8000-000000000001','','active',1),
	('w2','Two',false,now(),now(),'00000000-0000-4000-8000-000000000001','','active',1);
	INSERT INTO workspace_memberships(user_id,workspace_id,role,created_at)
	VALUES('`+userA+`','w1','workspace_member',now()),('`+userB+`','w1','workspace_member',now());
	CREATE TABLE workspace_chat_conversations(id text PRIMARY KEY,user_id uuid,workspace_id text,title text,revision bigint,updated_at timestamptz);
	CREATE TABLE workspace_agent_turns(id text PRIMARY KEY,conversation_id text);
	CREATE TABLE workspace_agent_events(event_id bigserial PRIMARY KEY,turn_id text,payload jsonb);
	CREATE TABLE task_orchestration_records(task_id text PRIMARY KEY,workspace_id text,status text,payload jsonb,revision bigint,updated_at timestamptz);`)
	for range 2 {
		if err = Migrate(t.Context(), pool); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

func execSQL(t *testing.T, pool *pgxpool.Pool, query string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func serviceFor(t *testing.T, pool *pgxpool.Pool, options Options) *Service {
	t.Helper()
	service, err := NewService(pool, options)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	return service
}

func readSnapshot(t *testing.T, service *Service, scope Scope) Snapshot {
	t.Helper()
	value, err := service.ReadSnapshot(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func awaitVersion(t *testing.T, sub *Subscription, topic, want string) Snapshot {
	t.Helper()
	if sub.Initial.Versions[topic] == want {
		return sub.Initial
	}
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case update, ok := <-sub.Updates:
			if !ok || update.Err != nil {
				t.Fatalf("subscription stopped: %v", update.Err)
			}
			if update.Snapshot.Versions[topic] == want {
				return update.Snapshot
			}
		case <-timeout.C:
			t.Fatalf("missing %s version %s", topic, want)
		}
	}
}

// 两实例真实 PG：业务事务回滚不推进水位；A 提交由 B 的唯一 LISTEN 唤醒。
// 只改 updated_at/revision 不触发 functions 刷新，私人目录不能串到其他用户。
func TestPostgresTransactionAndCrossInstance(t *testing.T) {
	pool := notificationPool(t)
	a := serviceFor(t, pool, Options{})
	b := serviceFor(t, pool, Options{})
	sub, err := b.Subscribe(t.Context(), scopeA)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	initial := readSnapshot(t, a, scopeA)
	if initial.Modes["serverless.functions"] != "notification" || initial.Modes["chat.roles"] != "legacy" {
		t.Fatal(initial.Modes)
	}
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = MarkChanged(t.Context(), tx, "chat.projects", scopeA); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := readSnapshot(t, a, scopeA); got.Versions["chat.projects"] != "0" {
		t.Fatal(got)
	}
	execSQL(t, pool, `INSERT INTO serverless_functions(workspace_id,id,name,flow_id,flow_version,repository,base_branch,gateway_id,model,created_by,revision,created_at,updated_at)
	VALUES('w1','f1','First','flow','1','repo','main','gateway','model',$1,1,now(),now())`, userA)
	awaitVersion(t, sub, "serverless.functions", "1")
	execSQL(t, pool, `UPDATE serverless_functions SET revision=revision+1,updated_at=now() WHERE id='f1'`)
	if got := readSnapshot(t, a, scopeA); got.Versions["serverless.functions"] != "1" {
		t.Fatal(got)
	}
	execSQL(t, pool, `INSERT INTO workspace_chat_conversations VALUES('c1',$1,'w1','Private',1,now())`, userA)
	awaitVersion(t, sub, "chat.conversations", "1")
	if got := readSnapshot(t, a, Scope{UserID: userB, WorkspaceID: "w1"}); got.Versions["chat.conversations"] != "0" {
		t.Fatal(got)
	}
	if _, err = a.ReadSnapshot(t.Context(), Scope{UserID: userA, WorkspaceID: "w2"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unauthorized: %v", err)
	}
}

// 相同观测摘要不推进环境水位。
func TestPostgresObservation(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{})
	var err error
	for _, digest := range []string{"epoch1:3", "epoch1:3", "epoch2:0"} {
		if err = service.Observe(t.Context(), Scope{UserID: userA}, "environment.personal", digest); err != nil {
			t.Fatal(err)
		}
	}
	if got := readSnapshot(t, service, scopeA); got.Versions["environment.personal"] != "2" {
		t.Fatal(got)
	}
	if err = service.Observe(t.Context(), scopeA, "environment.personal", "invalid-scope"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err = service.Observe(t.Context(), scopeA, "unknown", "x"); err == nil {
		t.Fatal("unknown topic accepted")
	}
}

// 升级保留历史语音数据和水位，撤除生产者并不再暴露旧 topic。
func TestPostgresRetiresLegacyVoiceWithoutDeletingData(t *testing.T) {
	pool := notificationPool(t)
	execSQL(t, pool, `CREATE TABLE platform_voice_config(id text PRIMARY KEY);
	CREATE TABLE voice_session_records(id text PRIMARY KEY);
	INSERT INTO platform_voice_config VALUES('config');
	INSERT INTO voice_session_records VALUES('session');
	INSERT INTO console_state_topics(topic,scope_kind,mode,enabled,producer_ready) VALUES('voice.capabilities','global','notification',true,true);
	INSERT INTO console_state_versions(topic,version) VALUES('voice.capabilities',7);
	CREATE TRIGGER console_state_changed AFTER INSERT OR UPDATE OR DELETE ON platform_voice_config
	FOR EACH ROW EXECUTE FUNCTION console_state_row_changed('voice.capabilities','global','revision,updated_at');`)
	for range 2 {
		if err := Migrate(t.Context(), pool); err != nil {
			t.Fatal(err)
		}
	}
	var config, session, version int
	var enabled, ready, trigger bool
	err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM platform_voice_config),
	 (SELECT count(*) FROM voice_session_records),
	 (SELECT version FROM console_state_versions WHERE topic='voice.capabilities'),
	 (SELECT enabled FROM console_state_topics WHERE topic='voice.capabilities'),
	 (SELECT producer_ready FROM console_state_topics WHERE topic='voice.capabilities'),
	 EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid='platform_voice_config'::regclass AND tgname='console_state_changed')`).Scan(&config, &session, &version, &enabled, &ready, &trigger)
	if err != nil || config != 1 || session != 1 || version != 7 || enabled || ready || trigger {
		t.Fatalf("legacy state config=%d session=%d version=%d enabled=%t ready=%t trigger=%t err=%v", config, session, version, enabled, ready, trigger, err)
	}
	snapshot := readSnapshot(t, serviceFor(t, pool, Options{}), scopeA)
	if _, exists := snapshot.Versions["voice.capabilities"]; exists {
		t.Fatalf("retired topic exposed: %+v", snapshot)
	}
}

// 模拟丢 NOTIFY：只改持久水位，由实例定时批量对账发现；重启保留 epoch。
func TestPostgresReconciliationAndRestart(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{ReconcileInterval: 20 * time.Millisecond})
	sub, err := service.Subscribe(t.Context(), scopeA)
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, pool, `INSERT INTO console_state_versions(topic,user_id,workspace_id,version) VALUES('chat.projects',$1,'w1',7)`, userA)
	awaitVersion(t, sub, "chat.projects", "7")
	epoch := sub.Initial.Epoch
	service.Close()
	next := serviceFor(t, pool, Options{})
	if got := readSnapshot(t, next, scopeA); got.Epoch != epoch || got.Versions["chat.projects"] != "7" {
		t.Fatal(got)
	}
}

// 同 scope 两连接只创建一个外部 watcher；最后连接取消会回收 watcher。
func TestScopeFollowerAndSlowConsumer(t *testing.T) {
	pool := notificationPool(t)
	var started, stopped atomic.Int32
	service := serviceFor(t, pool, Options{MaxSubscriptions: 2, FollowScope: func(ctx context.Context, scope Scope, s *Service) {
		started.Add(1)
		if err := s.Observe(ctx, scope, "chat.projects", "source:1"); err != nil {
			return
		}
		if err := s.SetScopeModes(scope, map[string]string{"chat.projects": "notification"}); err != nil {
			return
		}
		<-ctx.Done()
		stopped.Add(1)
	}})
	first, err := service.Subscribe(t.Context(), scopeA)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Subscribe(t.Context(), scopeA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Subscribe(t.Context(), scopeA); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	awaitVersion(t, first, "chat.projects", "1")
	for i := 2; i <= 50; i++ {
		if err = service.Observe(t.Context(), scopeA, "chat.projects", "source:"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	got := awaitVersion(t, second, "chat.projects", "50")
	if got.Modes["chat.projects"] != "notification" || started.Load() != 1 {
		t.Fatalf("scope watcher: %+v %d", got, started.Load())
	}
	first.Close()
	second.Close()
	service.Close()
	if stopped.Load() != 1 {
		t.Fatal("watcher not stopped")
	}
}

func TestReadScopesBatchAndNonUUIDUserID(t *testing.T) {
	pool := notificationPool(t)
	badScope := Scope{UserID: "not-a-uuid", WorkspaceID: "w1"}
	deniedScope := Scope{UserID: userA, WorkspaceID: "w2"}
	values, err := readScopes(t.Context(), pool, []Scope{scopeA, deniedScope, badScope})
	if err != nil {
		t.Fatal(err)
	}
	if values[scopeA].Err != nil || values[scopeA].Snapshot.Epoch == "" {
		t.Fatalf("expected allowed snapshot for scopeA, got %+v", values[scopeA])
	}
	if !errors.Is(values[deniedScope].Err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for deniedScope, got %v", values[deniedScope].Err)
	}
	if !errors.Is(values[badScope].Err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for badScope, got %v", values[badScope].Err)
	}
}
