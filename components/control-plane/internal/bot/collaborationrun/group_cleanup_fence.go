package collaborationrun

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// 群行锁与 ConfirmChannelDissolved 共用；别名写入也锁定当前权威群。
// 子表触发器覆盖直接 SQL 写入，不能仅依赖运行时停止或上层授权。
const groupCleanupFenceSchema = `
CREATE OR REPLACE FUNCTION fusion_require_live_work_group(requested_group text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE canonical_group text; locked_group text; found_group boolean := false;
BEGIN
 IF requested_group IS NULL OR requested_group = '' THEN
  RAISE EXCEPTION 'group work requires group identity' USING ERRCODE='23514';
 END IF;
 SELECT group_id INTO canonical_group FROM fusion_group_aliases WHERE alias_group_id=requested_group;
 canonical_group := coalesce(canonical_group, requested_group);
 FOR locked_group IN SELECT id FROM fusion_group_chats WHERE id IN (requested_group,canonical_group) ORDER BY id FOR UPDATE LOOP
  found_group := true;
 END LOOP;
 -- 等待群行锁期间别名可能已归并；持有 alias 群行锁后重读权威映射。
 SELECT coalesce((SELECT group_id FROM fusion_group_aliases WHERE alias_group_id=requested_group),requested_group) INTO canonical_group;
 PERFORM id FROM fusion_group_chats WHERE id=canonical_group FOR UPDATE;
 IF NOT found_group OR NOT FOUND OR EXISTS(SELECT 1 FROM fusion_group_dissolutions WHERE group_id IN (requested_group,canonical_group)) THEN
  RAISE EXCEPTION 'group work is dissolved or unavailable' USING ERRCODE='23514';
 END IF;
END $$;
CREATE OR REPLACE FUNCTION fusion_require_live_work_root(requested_root text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE root_kind text; root_group text;
BEGIN
 SELECT audience_kind,audience_id INTO root_kind,root_group FROM collaboration_roots WHERE id=requested_root;
 IF NOT FOUND THEN
  RAISE EXCEPTION 'group work root is unavailable' USING ERRCODE='23503';
 END IF;
 IF root_kind='group' THEN PERFORM fusion_require_live_work_group(root_group); END IF;
END $$;
CREATE OR REPLACE FUNCTION fusion_guard_collaboration_group_write() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_TABLE_NAME='collaboration_roots' THEN
  IF TG_OP='UPDATE' AND OLD.audience_kind='group' THEN PERFORM fusion_require_live_work_group(OLD.audience_id); END IF;
  IF NEW.audience_kind='group' THEN PERFORM fusion_require_live_work_group(NEW.audience_id); END IF;
 ELSIF TG_TABLE_NAME='collaboration_share_snapshots' THEN
  IF TG_OP='UPDATE' AND NEW.source_root_id IS NULL AND (to_jsonb(NEW)-'source_root_id')=(to_jsonb(OLD)-'source_root_id') THEN RETURN NEW; END IF;
  PERFORM fusion_require_live_work_group(NEW.target_audience_id);
  IF NEW.group_root_id IS NOT NULL THEN PERFORM fusion_require_live_work_root(NEW.group_root_id); END IF;
 ELSIF TG_TABLE_NAME='collaboration_continuation_items' THEN
  PERFORM fusion_require_live_work_root((SELECT root_id FROM collaboration_continuations WHERE id=NEW.continuation_id));
 ELSIF TG_TABLE_NAME='collaboration_outbox' AND NEW.root_id LIKE 'window:%' THEN
  RETURN NEW;
 ELSE
  PERFORM fusion_require_live_work_root(NEW.root_id);
 END IF;
 RETURN NEW;
END $$;`

var groupCleanupGuardTables = []string{
	"collaboration_roots", "collaboration_participants", "collaboration_delegations",
	"collaboration_continuations", "collaboration_continuation_items", "collaboration_outbox",
	"collaboration_coordinator_activations", "collaboration_enrollment_intents", "collaboration_work_changes",
	"collaboration_work_notices", "collaboration_review_receipts", "collaboration_deliveries",
	"collaboration_channel_participations", "collaboration_business_receipts", "collaboration_share_snapshots",
	"collaboration_thread_continuation_receipts", "collaboration_thread_executions",
}

// MigrateGroupCleanup 在群和 Work 常规迁移后安装永久解散写围栏，可重复调用。
// 触发器同时保护仓库方法和直接 SQL；私聊 root 不需要群身份。
func (r *PostgresRepository) MigrateGroupCleanup(ctx context.Context) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, groupCleanupFenceSchema); err != nil {
			return err
		}
		for _, table := range groupCleanupGuardTables {
			query := fmt.Sprintf(`DROP TRIGGER IF EXISTS fusion_group_work_fence ON %s;
CREATE TRIGGER fusion_group_work_fence BEFORE INSERT OR UPDATE ON %s FOR EACH ROW EXECUTE FUNCTION fusion_guard_collaboration_group_write()`, table, table)
			if _, err := tx.Exec(ctx, query); err != nil {
				return err
			}
		}
		return nil
	})
}
