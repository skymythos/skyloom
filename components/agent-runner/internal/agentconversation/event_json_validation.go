package agentconversation

import "context"

// partial索引只负责有效事件的定位，不能把坏JSON伪装成没有事件。
// 单独的坏行索引让目标读取先显式失败，而不需反复解码全部有效历史。
func checkEventDocuments(ctx context.Context, q queryer, conversation, turn string) error {
	query := `SELECT EXISTS(SELECT 1 FROM events WHERE conversation=? AND NOT json_valid(document)`
	args := []any{conversation}
	if turn != "" {
		query += ` AND turn=?`
		args = append(args, turn)
	}
	var malformed bool
	if err := q.QueryRowContext(ctx, query+`)`, args...).Scan(&malformed); err != nil {
		return err
	}
	if malformed {
		return ErrInvalid
	}
	return nil
}
