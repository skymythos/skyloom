package workspaceagent

import (
	"context"
	"fmt"
	"slices"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

type pgHistoryMessage struct {
	message Message
	at      time.Time
	cursor  api.MessageCursor
}

func readPGHistoryMessages(ctx context.Context, tx pgx.Tx, conv string, query api.HistoryQuery) ([]pgHistoryMessage, bool, error) {
	clause, args, err := pgHistoryMessageBounds(ctx, tx, conv, query)
	if err != nil {
		return nil, false, err
	}
	args = append(args, query.Limit+1)
	querySQL := `SELECT ` + messageColumns + ` FROM workspace_chat_messages WHERE conversation_id=$1 AND delivered_at IS NOT NULL` + clause + fmt.Sprintf(` ORDER BY delivered_at DESC,id DESC LIMIT $%d`, len(args))
	rows, err := tx.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	result, size, more := []pgHistoryMessage{}, 0, false
	for rows.Next() {
		message, err := scanMessage(rows)
		if err != nil {
			return nil, false, err
		}
		bytes, err := pgHistoryMessageBytes(message)
		if err != nil {
			return nil, false, err
		}
		if len(result) == query.Limit || len(result) > 0 && size+bytes > hostedHistoryPageBytes {
			more = true
			break
		}
		cursor := pgMessageCursor(message)
		if cursor.Ordinal > 0 {
			message.Ordinal = cursor.Ordinal
		}
		item := pgHistoryMessage{message: message, at: *message.DeliveredAt, cursor: cursor}
		result, size = append(result, item), size+bytes
	}
	slices.Reverse(result)
	return result, more, rows.Err()
}

func pgHistoryMessageBounds(ctx context.Context, tx pgx.Tx, conv string, query api.HistoryQuery) (string, []any, error) {
	args := []any{conv}
	if query.MessageID != "" {
		var at *time.Time
		err := tx.QueryRow(ctx, `SELECT delivered_at FROM workspace_chat_messages WHERE conversation_id=$1 AND id=$2`, conv, query.MessageID).Scan(&at)
		if err != nil {
			return "", nil, pgHistoryNotFound(err)
		}
		if at == nil {
			// 未交付的源消息没有历史排序位置，普通历史读至其创建位置，源消息由执行上下文补齐。
			err = tx.QueryRow(ctx, `SELECT created_at FROM workspace_chat_messages WHERE conversation_id=$1 AND id=$2`, conv, query.MessageID).Scan(&at)
		}
		return ` AND (delivered_at,id)<=($2,$3)`, append(args, at, query.MessageID), err
	}
	if query.Before == nil {
		return "", args, nil
	}
	at, err := pgBeforeTimestamp(ctx, tx, conv, *query.Before)
	return ` AND (delivered_at,id)<($2,$3)`, append(args, at, query.Before.ID), err
}

func resolvePGHistoryLocation(ctx context.Context, tx pgx.Tx, conv string, query *api.HistoryQuery) error {
	if query.TurnID == "" {
		return nil
	}
	err := tx.QueryRow(ctx, `SELECT message_id FROM workspace_agent_turns WHERE conversation_id=$1 AND id=$2`, conv, query.TurnID).Scan(&query.MessageID)
	return pgHistoryNotFound(err)
}

// PG按微秒保存交付时间，普通Ordinal精确落在JS安全整数内。极旧/极远日期用0标记并按ID恢复真实时间。
func pgMessageCursor(message Message) api.MessageCursor {
	ordinal := message.DeliveredAt.UnixMicro()
	if ordinal < 0 || ordinal > 1<<53-1 {
		ordinal = 0
	}
	return api.MessageCursor{Ordinal: ordinal, ID: message.ID}
}

func pgBeforeTimestamp(ctx context.Context, tx pgx.Tx, conv string, cursor api.MessageCursor) (time.Time, error) {
	if cursor.Ordinal != 0 {
		return time.UnixMicro(cursor.Ordinal).UTC(), nil
	}
	var at time.Time
	err := tx.QueryRow(ctx, `SELECT delivered_at FROM workspace_chat_messages WHERE conversation_id=$1 AND id=$2 AND delivered_at IS NOT NULL`, conv, cursor.ID).Scan(&at)
	return at, pgHistoryNotFound(err)
}
