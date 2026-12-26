package notification

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"fmt"
	"maps"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

type producer struct {
	table, topic, scope, ignored string
	complete                     bool
}

var producers = []producer{
	{"user_personal_development_environments", "environment.personal", "user", "revision,updated_at,last_activity_at,lease_count", false},
	{"workspace_chat_conversations", "chat.conversations", "user_workspace", "revision", false},
	{"chat_sandbox_wake_intakes", "chat.conversations", "user_workspace", "attempt_count,next_attempt_at,updated_at", false},
	{"chat_authorization_waits", "chat.conversations", "user_workspace", "updated_at", false},
	{"serverless_functions", "serverless.functions", "workspace", "revision,updated_at", true},
	{"serverless_triggers", "serverless.functions", "workspace", "revision,updated_at", true},
	{"task_orchestration_records", "tasks.summary", "workspace", "revision,updated_at", true},
}

// Migrate 在领域表建好后幂等安装事务触发器。缺失领域表保持 legacy。
// 例如回放迁移不重置 epoch/人工撤销的 mode；业务 UPDATE 失败会连同水位一起回滚。
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return ErrInvalid
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1644289381)`); err != nil {
		return err
	}
	fresh, err := initializeSchema(ctx, tx)
	if err != nil {
		return err
	}
	if err = retireVoiceProducer(ctx, tx); err != nil {
		return err
	}
	for _, value := range producers {
		if err = installProducer(ctx, tx, value, fresh); err != nil {
			return err
		}
	}
	if err = installChatWake(ctx, tx); err != nil {
		return err
	}
	if err = installRoleProducers(ctx, tx); err != nil {
		return err
	}
	if err = updateProducerReadiness(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func retireVoiceProducer(ctx context.Context, tx pgx.Tx) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('platform_voice_config') IS NOT NULL`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		if _, err := tx.Exec(ctx, `DROP TRIGGER IF EXISTS console_state_changed ON platform_voice_config`); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE console_state_topics SET enabled=false, producer_ready=false WHERE topic='voice.capabilities' AND (enabled OR producer_ready)`)
	return err
}

func initializeSchema(ctx context.Context, tx pgx.Tx) (bool, error) {
	schema, err := migrations.ReadFile("migrations/001_notifications.sql")
	if err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, string(schema)); err != nil {
		return false, fmt.Errorf("migrate notifications: %w", err)
	}
	epoch := make([]byte, 16)
	if _, err = rand.Read(epoch); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO console_state_metadata(epoch) VALUES($1) ON CONFLICT DO NOTHING`, hex.EncodeToString(epoch))
	return tag.RowsAffected() == 1, err
}

func installChatWake(ctx context.Context, tx pgx.Tx) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('workspace_agent_events') IS NOT NULL`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	_, err := tx.Exec(ctx, `CREATE OR REPLACE FUNCTION console_chat_event_inserted() RETURNS trigger LANGUAGE plpgsql AS $$
	DECLARE conversation text;
	BEGIN
	 SELECT conversation_id INTO conversation FROM workspace_agent_turns WHERE id=NEW.turn_id;
	 IF conversation IS NOT NULL THEN
	  PERFORM pg_notify('fusion_console_chat',CASE WHEN octet_length(conversation)<4000 THEN conversation ELSE '' END);
	 END IF;
	 RETURN NEW;
	END $$;
	DROP TRIGGER IF EXISTS console_chat_event_inserted ON workspace_agent_events;
	CREATE TRIGGER console_chat_event_inserted AFTER INSERT ON workspace_agent_events
	FOR EACH ROW EXECUTE FUNCTION console_chat_event_inserted();`)
	return err
}

func installProducer(ctx context.Context, tx pgx.Tx, value producer, fresh bool) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, value.table).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	table := pgx.Identifier{value.table}.Sanitize()
	query := fmt.Sprintf(`DROP TRIGGER IF EXISTS console_state_changed ON %s;
	CREATE TRIGGER console_state_changed AFTER INSERT OR UPDATE OR DELETE ON %s
	FOR EACH ROW EXECUTE FUNCTION console_state_row_changed('%s','%s','%s')`, table, table, value.topic, value.scope, value.ignored)
	if _, err := tx.Exec(ctx, query); err != nil {
		return fmt.Errorf("install producer %s: %w", value.table, err)
	}
	if fresh && value.complete {
		_, err := tx.Exec(ctx, `UPDATE console_state_topics SET mode='notification' WHERE topic=$1`, value.topic)
		return err
	}
	return nil
}

// MarkChanged 接受调用者已有事务，用于非表生产者或桥接持久投影。
// 例如 user scope 的环境变更必须令 WorkspaceID 为空；不支持任意 scope/未知 topic。
// 事务提交前不会广播；失败则由调用者回滚，不允许在业务提交后补写来伪装原子性。
func MarkChanged(ctx context.Context, tx pgx.Tx, topic string, scope Scope) error {
	if tx == nil {
		return ErrInvalid
	}
	var kind string
	if err := tx.QueryRow(ctx, `SELECT scope_kind FROM console_state_topics WHERE topic=$1`, topic).Scan(&kind); err != nil {
		return fmt.Errorf("notification topic: %w", err)
	}
	if !validTopicScope(kind, scope) {
		return ErrInvalid
	}
	_, err := tx.Exec(ctx, `SELECT console_state_mark($1,$2,$3)`, topic, scope.UserID, scope.WorkspaceID)
	return err
}

func validTopicScope(kind string, scope Scope) bool {
	switch kind {
	case "user":
		return scope.UserID != "" && scope.WorkspaceID == ""
	case "user_workspace":
		return scope.UserID != "" && scope.WorkspaceID != ""
	case "workspace":
		return scope.UserID == "" && scope.WorkspaceID != ""
	case "global":
		return scope == (Scope{})
	default:
		return false
	}
}

// scopesQuery 为实例全部活跃范围一次读取版本和权限，不为每条 SSE 建立 DB 轮询。
// 私人范围始终用服务器身份选择；共享 topic 只携带水位，不包含其他用户的资源 ID。
const scopesQuery = `WITH scopes AS (
 SELECT * FROM unnest($1::text[], $2::text[]) AS s("userId", "workspaceId")
), parsed_scopes AS (
 SELECT s."userId", s."workspaceId",
  CASE WHEN s."userId" ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN s."userId"::uuid END AS user_uuid
 FROM scopes s
), access AS MATERIALIZED (
 SELECT s."userId", s."workspaceId", (s.user_uuid IS NOT NULL AND EXISTS(
  SELECT 1 FROM users u JOIN workspaces w ON w.id=s."workspaceId"
  WHERE u.id=s.user_uuid AND u.status='active' AND w.status='active' AND (
   EXISTS(SELECT 1 FROM system_admins a WHERE a.user_id=u.id) OR
   EXISTS(SELECT 1 FROM workspace_memberships m WHERE m.user_id=u.id AND m.workspace_id=w.id) OR
   EXISTS(SELECT 1 FROM organization_memberships m WHERE m.user_id=u.id AND m.organization_id=w.organization_id
    AND (w.is_public OR m.role IN ('admin','operations')))))) AS allowed
 FROM parsed_scopes s
)
SELECT a."userId",a."workspaceId",a.allowed,m.epoch,m.config_revision::text,
 jsonb_object_agg(t.topic,COALESCE(v.version,0)::text),
 jsonb_object_agg(t.topic,CASE WHEN t.enabled AND t.producer_ready THEN t.mode ELSE 'legacy' END),
 jsonb_object_agg(t.topic,t.enabled AND t.producer_ready)
FROM access a
CROSS JOIN (SELECT epoch, config_revision FROM console_state_metadata LIMIT 1) m
CROSS JOIN console_state_topics t
LEFT JOIN console_state_versions v ON v.topic=t.topic
 AND v.user_id=CASE WHEN t.scope_kind IN ('user','user_workspace') THEN a."userId" ELSE '' END
 AND v.workspace_id=CASE WHEN t.scope_kind IN ('workspace','user_workspace') THEN a."workspaceId" ELSE '' END
WHERE t.topic <> 'voice.capabilities'
GROUP BY a."userId",a."workspaceId",a.allowed,m.epoch,m.config_revision`

func readScopes(ctx context.Context, pool *pgxpool.Pool, scopes []Scope) (map[Scope]Update, error) {
	userIDs := make([]string, len(scopes))
	workspaceIDs := make([]string, len(scopes))
	for i, s := range scopes {
		userIDs[i] = s.UserID
		workspaceIDs[i] = s.WorkspaceID
	}
	rows, err := pool.Query(ctx, scopesQuery, userIDs, workspaceIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make(map[Scope]Update, len(scopes))
	for rows.Next() {
		var scope Scope
		var snapshot Snapshot
		var allowed bool
		if err = rows.Scan(&scope.UserID, &scope.WorkspaceID, &allowed, &snapshot.Epoch, &snapshot.ConfigEpoch, &snapshot.Versions, &snapshot.Modes, &snapshot.enabled); err != nil {
			return nil, err
		}
		update := Update{Snapshot: snapshot}
		update.Snapshot.baseModes = maps.Clone(snapshot.Modes)
		if !allowed {
			update = Update{Err: ErrForbidden}
		}
		values[scope] = update
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(values) != len(scopes) {
		return nil, fmt.Errorf("notification metadata missing")
	}
	return values, nil
}
