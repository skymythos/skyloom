package workspaceagent

import (
	"context"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

// ListConversationPage 在一致快照内完成所有者、空间、类型和排除过滤，再计数/取页。
func (r *PostgresRepository) ListConversationPage(ctx context.Context, owner, workspace string, kind ConversationType, query api.ConversationListQuery) (ConversationPage, error) {
	if r == nil || r.pool == nil || !validConversationListScope(owner, workspace, kind, query) {
		return ConversationPage{}, ErrInvalid
	}
	if query.Archived != nil && *query.Archived {
		return ConversationPage{Items: []Conversation{}, Total: 0}, nil
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ConversationPage{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	filter := `user_id=$1 AND workspace_id=$2 AND deleted_at IS NULL AND ($3='' OR conversation_type=$3) AND NOT (id=ANY(COALESCE($4::text[],ARRAY[]::text[])))`
	args := []any{owner, workspace, kind, query.ExcludedIDs}
	page := ConversationPage{Items: []Conversation{}}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM workspace_chat_conversations WHERE `+filter, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	args = append(args, query.Limit, query.Offset)
	rows, err := tx.Query(ctx, `SELECT `+conversationColumns+` FROM workspace_chat_conversations WHERE `+filter+` ORDER BY updated_at DESC,id LIMIT $5 OFFSET $6`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		item, scanErr := scanConversation(rows)
		if scanErr != nil {
			return page, scanErr
		}
		page.Items = append(page.Items, item)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	rows.Close()
	return page, tx.Commit(ctx)
}
