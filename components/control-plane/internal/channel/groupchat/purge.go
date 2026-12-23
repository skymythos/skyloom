package groupchat

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type groupContentDeleter interface {
	DeleteGroupContent(context.Context, string) error
}

// DeleteGroupData 在确认解散后删除群正文与元数据；永久解散标记保留以拒绝迟到事件。
// 对象删除失败时元数据仍在，重试不会丢失清理范围。
func (s *Service) DeleteGroupData(ctx context.Context, id string) error {
	if err := s.RequireDissolved(ctx, id); err != nil {
		return err
	}
	deleter, ok := s.bodies.(groupContentDeleter)
	if !ok {
		return ErrWaitingContext
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	ids, err := dissolutionGroupIDs(ctx, tx, id)
	if err != nil {
		return err
	}
	for _, groupID := range ids {
		if err = s.deleteNativeMemories(ctx, tx, groupID); err != nil {
			return err
		}
		if err = deleter.DeleteGroupContent(ctx, groupID); err != nil {
			return err
		}
	}
	if err = deleteGroupRows(ctx, tx, ids); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func dissolutionGroupIDs(ctx context.Context, tx pgx.Tx, id string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM fusion_group_chats WHERE id=$1 OR id IN (SELECT alias_group_id FROM fusion_group_aliases WHERE group_id=$1) ORDER BY id FOR UPDATE`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{id}
	for rows.Next() {
		var groupID string
		if err = rows.Scan(&groupID); err != nil {
			return nil, err
		}
		if groupID != id {
			ids = append(ids, groupID)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for _, groupID := range ids {
		if _, err = tx.Exec(ctx, `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1) ON CONFLICT DO NOTHING`, groupID); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func DeleteOptionalGroupTables(ctx context.Context, tx pgx.Tx, ids []string) error {
	optionalGroupTables := []string{
		"fusion_group_message_claims",
		"fusion_group_delegations",
		"fusion_group_schedule_proposals",
		"fusion_group_schedule_runs",
		"fusion_group_schedules",
		"fusion_group_agents",
	}
	var hasAutopilotRoutes bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('autopilot_im_routes') IS NOT NULL`).Scan(&hasAutopilotRoutes); err != nil {
		return err
	}
	if hasAutopilotRoutes {
		if _, err := tx.Exec(ctx, `DELETE FROM autopilot_im_routes WHERE chat_id IN (SELECT external_group_id FROM fusion_group_channels WHERE group_id=ANY($1) AND external_group_id<>'')`, ids); err != nil {
			return err
		}
	}
	for _, tbl := range optionalGroupTables {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, tbl).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			continue
		}
		if _, err := tx.Exec(ctx, `DELETE FROM `+tbl+` WHERE group_id=ANY($1)`, ids); err != nil {
			return err
		}
	}
	return nil
}

func DeleteGroupExecutionAndOptionalRows(ctx context.Context, pool *pgxpool.Pool, ids []string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	queries := []string{
		`DELETE FROM fusion_group_execution_cards WHERE execution_id IN (SELECT id FROM fusion_group_executions WHERE group_id=ANY($1))`,
		`DELETE FROM fusion_group_executions WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_execution_conversations WHERE group_id=ANY($1)`,
	}
	for _, query := range queries {
		if _, err = tx.Exec(ctx, query, ids); err != nil {
			return err
		}
	}
	if err = DeleteOptionalGroupTables(ctx, tx, ids); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func deleteGroupRows(ctx context.Context, tx pgx.Tx, ids []string) error {
	if err := DeleteOptionalGroupTables(ctx, tx, ids); err != nil {
		return err
	}
	// 删除顺序遵循外键；别名及其日志一并属于同一已解散群。
	queries := []string{
		`DELETE FROM fusion_group_outbox WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_invocations WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_legacy_events WHERE origin_topic_id IN (SELECT id FROM fusion_group_topics WHERE group_id=ANY($1)) OR topic_id IN (SELECT id FROM fusion_group_topics WHERE group_id=ANY($1))`,
		`DELETE FROM fusion_group_admissions WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_consumers WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_snapshots WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_memory_refs WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_memory_requests WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_events WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_topic_aliases WHERE alias_topic_id IN (SELECT id FROM fusion_group_topics WHERE group_id=ANY($1)) OR topic_id IN (SELECT id FROM fusion_group_topics WHERE group_id=ANY($1))`,
		`DELETE FROM fusion_group_aliases WHERE group_id=ANY($1) OR alias_group_id=ANY($1)`,
		`DELETE FROM fusion_group_member_history WHERE topic_id IN (SELECT id FROM fusion_group_topics WHERE group_id=ANY($1))`,
		`DELETE FROM fusion_group_collection_topics WHERE topic_id IN (SELECT id FROM fusion_group_topics WHERE group_id=ANY($1))`,
		`DELETE FROM fusion_group_channels WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_channel_identities WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_members WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_topics WHERE group_id=ANY($1)`,
		`DELETE FROM fusion_group_chats WHERE id=ANY($1)`,
	}
	for _, query := range queries {
		if _, err := tx.Exec(ctx, query, ids); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) deleteNativeMemories(ctx context.Context, tx pgx.Tx, id string) error {
	if s.memory == nil {
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM fusion_group_memory_refs WHERE group_id=$1`, id).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return ErrWaitingContext
		}
		return nil
	}
	return s.memoryForTx(tx).PurgeScope(ctx, groupMemoryScope(id), store.Actor{ID: "system", Role: "groupchat"})
}
