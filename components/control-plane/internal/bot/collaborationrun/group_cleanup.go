package collaborationrun

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// GroupCleanupScope 只含已确认解散群及别名的专属 root，不沿分享源扩张范围。
// 调用方须在删除 root SQL 前删除这些 root 的对象正文；正文失败时保留 SQL 以便重新收集。
type GroupCleanupScope struct {
	GroupIDs []string
	RootIDs  []string
}

// CollectGroupScope 检查永久解散事实，将别名一并 fence，再收集群专属 Work。
// 可重复调用；不会读取或收集私聊源 root。
// 例如 g 已解散且 a 是别名 → 返回 g/a 的群 roots；g 仍有效 → ErrForbidden，不修改数据。
func (r *PostgresRepository) CollectGroupScope(ctx context.Context, groupID string) (GroupCleanupScope, error) {
	if strings.TrimSpace(groupID) == "" {
		return GroupCleanupScope{}, ErrInvalid
	}
	var scope GroupCleanupScope
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		scope.GroupIDs, err = collectDissolvedWorkGroups(ctx, tx, groupID)
		if err != nil {
			return err
		}
		scope.RootIDs, err = scanIDs(ctx, tx, `SELECT id FROM collaboration_roots WHERE audience_kind='group' AND audience_id=ANY($1::text[]) ORDER BY id`, scope.GroupIDs)
		return err
	})
	return scope, err
}

func collectDissolvedWorkGroups(ctx context.Context, tx pgx.Tx, id string) ([]string, error) {
	var confirmed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_dissolutions WHERE group_id=$1)`, id).Scan(&confirmed); err != nil {
		return nil, err
	}
	if !confirmed {
		return nil, ErrForbidden
	}
	ids, err := scanIDs(ctx, tx, `WITH canonical AS (
 SELECT coalesce((SELECT group_id FROM fusion_group_aliases WHERE alias_group_id=$1),$1) AS id
) SELECT $1::text UNION SELECT id FROM canonical UNION SELECT alias_group_id FROM fusion_group_aliases WHERE group_id=(SELECT id FROM canonical) ORDER BY 1`, id)
	if err != nil {
		return nil, err
	}
	// 只锁群行，不同时锁 roots，避免与先持 root 锁的存量写路径形成锁序环。
	if _, err = scanIDs(ctx, tx, `SELECT id FROM fusion_group_chats WHERE id=ANY($1::text[]) ORDER BY id FOR UPDATE`, ids); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_dissolutions(group_id) SELECT unnest($1::text[]) ON CONFLICT DO NOTHING`, ids)
	return ids, err
}

// DeleteGroupData 删除已解散群的 Work SQL 和子表；调用方必须先成功删除 root 对象正文。
// 重新按 audience 选择 roots，不能由外部传入源 root；事务失败可安全重试。
func (r *PostgresRepository) DeleteGroupData(ctx context.Context, groupID string) error {
	scope, err := r.CollectGroupScope(ctx, groupID)
	if err != nil {
		return err
	}
	return r.withTx(ctx, func(tx pgx.Tx) error {
		roots, err := scanIDs(ctx, tx, `SELECT id FROM collaboration_roots WHERE audience_kind='group' AND audience_id=ANY($1::text[]) ORDER BY id FOR UPDATE`, scope.GroupIDs)
		if err != nil {
			return err
		}
		return deleteGroupWorkRows(ctx, tx, scope.GroupIDs, roots)
	})
}

func deleteGroupWorkRows(ctx context.Context, tx pgx.Tx, groups, roots []string) error {
	// 本群分享副本删除，其他群已拥有的副本仅解除来源 FK；私人 source root 保留。
	if _, err := tx.Exec(ctx, `DELETE FROM collaboration_share_snapshots WHERE group_root_id=ANY($1::text[]) OR target_audience_id=ANY($2::text[])`, roots, groups); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE collaboration_share_snapshots SET source_root_id=NULL WHERE source_root_id=ANY($1::text[])`, roots); err != nil {
		return err
	}
	queries := []string{
		`DELETE FROM collaboration_coordinator_activations WHERE root_id=ANY($1::text[])`,
		`DELETE FROM collaboration_thread_continuation_receipts WHERE root_id=ANY($1::text[])`,
		`DELETE FROM collaboration_thread_executions WHERE root_id=ANY($1::text[])`,
		`DELETE FROM collaboration_continuation_items WHERE continuation_id IN (SELECT id FROM collaboration_continuations WHERE root_id=ANY($1::text[]))`,
		`DELETE FROM collaboration_outbox WHERE root_id=ANY($1::text[])`,
		`DELETE FROM collaboration_roots WHERE id=ANY($1::text[]) AND audience_kind='group'`,
	}
	for _, query := range queries {
		if _, err := tx.Exec(ctx, query, roots); err != nil {
			return err
		}
	}
	return nil
}
