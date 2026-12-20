package agentconversation

import (
	"context"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// PendingLearning 按最久未轮询顺序返回至多 20 个已提交的 Turn 引用。
// 查询与轮询水位在同一事务内，失败引用保留但不会永久占住队首。
func (s *Store) PendingLearning(ctx context.Context) ([]api.LearningSource, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT l.turn,c.workspace,c.id,json_extract(c.document,'$.projectId') FROM learning_outbox l JOIN turns t ON t.id=l.turn JOIN conversations c ON c.id=t.conversation WHERE l.delivered=0 AND c.deleted=0 ORDER BY l.polled_at,l.rowid LIMIT 20`)
	if err != nil {
		return nil, err
	}
	result := []api.LearningSource{}
	for rows.Next() {
		var v api.LearningSource
		var project *string
		if err = rows.Scan(&v.TurnID, &v.WorkspaceID, &v.ConversationID, &project); err != nil {
			rows.Close()
			return nil, err
		}
		if project != nil {
			v.ProjectID = *project
		}
		result = append(result, v)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(result) > 0 {
		var nextPoll int64
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(polled_at),0)+1 FROM learning_outbox`).Scan(&nextPoll); err != nil {
			return nil, err
		}
		for _, source := range result {
			if _, err = tx.ExecContext(ctx, `UPDATE learning_outbox SET polled_at=? WHERE turn=? AND delivered=0`, nextPoll, source.TurnID); err != nil {
				return nil, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) CompleteLearning(ctx context.Context, ws, conv, turn string) error {
	if _, err := s.conversation(ctx, s.db, ws, conv); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE learning_outbox SET delivered=1 WHERE turn IN (SELECT id FROM turns WHERE id=? AND conversation=? AND json_extract(document,'$.workspaceId')=?)`, turn, conv, ws)
	return err
}

// LearningText 仅在当前所有者的有效来源范围内按需取一轮对话；不写额外正文副本。
func (s *Store) LearningText(ctx context.Context, ws, conv, turn string) (string, error) {
	if _, err := s.conversation(ctx, s.db, ws, conv); err != nil {
		return "", err
	}
	var source, reply, rawTurn []byte
	err := s.db.QueryRowContext(ctx, `SELECT m.document,COALESCE(r.document,'{}'),t.document FROM turns t JOIN messages m ON m.id=json_extract(t.document,'$.messageId') LEFT JOIN messages r ON r.id=t.id||'-reply' WHERE t.id=? AND json_extract(t.document,'$.workspaceId')=? AND t.conversation=? AND t.status IN ('succeeded','failed','canceled')`, turn, ws, conv).Scan(&source, &reply, &rawTurn)
	if err != nil {
		return "", err
	}
	var user, assistant api.Message
	var outcome api.Turn
	if json.Unmarshal(source, &user) != nil || json.Unmarshal(reply, &assistant) != nil || json.Unmarshal(rawTurn, &outcome) != nil {
		return "", ErrInvalid
	}
	return "User:\n" + learningExcerpt(user.Text, 3000) + "\n\nAssistant:\n" + learningExcerpt(assistant.Text, 4500) + "\n\nOutcome: " + outcome.Status + "\nFailure: " + learningExcerpt(outcome.FailureCode+" "+outcome.FailureMessage, 1000), nil
}

func learningExcerpt(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	// 按 UTF-8 边界截断，限制单次模型输入而非保留整份历史。
	cut := maxBytes
	for cut > 0 && text[cut]&0xc0 == 0x80 {
		cut--
	}
	return text[:cut]
}
