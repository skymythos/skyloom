package agentconversation

import (
	"context"
	"database/sql"
	"errors"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Store) projectRecallContext(ctx context.Context, tx *sql.Tx, request api.Request, q api.ProjectWorkRecallRequest, work api.ProjectWorkRecallThread) (api.ProjectWorkRecallResponse, error) {
	source, origin, err := s.recallSourceTurn(ctx, tx, request, q, work)
	if err != nil {
		return api.ProjectWorkRecallResponse{}, err
	}
	if source.ID != "" {
		work.SourceTurnID = source.ID
		work.SourceMessageID = source.MessageID
	}
	result := api.ProjectWorkRecallResponse{Work: &work, Items: []api.ProjectWorkRecallThread{}, Messages: []api.ProjectWorkRecallMessage{}}
	if q.MessageID != "" {
		message, err := recallSelectedMessage(ctx, tx, q, work, source)
		result.Message = &message
		return result, err
	}
	if !q.ReadSource {
		result.Messages, result.BeforeMessageID, err = recallMessagePage(ctx, tx, work.ID, "", "", q.BeforeMessageID, q.Limit)
		if err != nil {
			return result, err
		}
	}
	result.Source, err = recallSourcePage(ctx, tx, q, work, source, origin)
	return result, err
}

// recallSourceTurn 优先使用受管派发的来源，历史记录再从同执行代次的子 Turn 恢复。
// 不要求原主 Turn 仍在运行，也不修改旧创建指纹；来源必须仍属于同一主会话。
func (s *Store) recallSourceTurn(ctx context.Context, tx *sql.Tx, request api.Request, q api.ProjectWorkRecallRequest, work api.ProjectWorkRecallThread) (api.Turn, string, error) {
	id, origin := work.SourceTurnID, "thread"
	var accepted string
	err := tx.QueryRowContext(ctx, `SELECT json_extract(document,'$.threadSourceTurnId') FROM turns WHERE conversation=?
 AND COALESCE(json_extract(document,'$.executionGeneration'),0)=? AND COALESCE(json_extract(document,'$.threadSourceTurnId'),'')<>'' ORDER BY ordinal DESC LIMIT 1`, work.ID, work.ExecutionGeneration).Scan(&accepted)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return api.Turn{}, "", err
	}
	if accepted != "" {
		id, origin = accepted, "accepted_turn"
	}
	if q.SourceTurnID != "" {
		if id != "" && id != q.SourceTurnID {
			return api.Turn{}, "", ErrForbidden
		}
		if id == "" {
			id, origin = q.SourceTurnID, "dispatch"
		}
	}
	if id == "" {
		return api.Turn{}, "not_recorded", nil
	}
	turn, err := s.turn(ctx, tx, request.WorkspaceID, q.ParentConversationID, id)
	if errors.Is(err, ErrNotFound) {
		return api.Turn{}, origin, nil
	}
	if err != nil {
		return turn, origin, err
	}
	messageID := q.SourceMessageID
	if messageID == "" && work.SourceTurnID == id {
		messageID = work.SourceMessageID
	}
	if messageID != "" {
		turn.MessageID, err = s.verifiedSourceMessage(ctx, tx, request.WorkspaceID, q.ParentConversationID, turn.ID, messageID)
	}
	return turn, origin, err
}

func recallSourcePage(ctx context.Context, tx *sql.Tx, q api.ProjectWorkRecallRequest, work api.ProjectWorkRecallThread, source api.Turn, origin string) (*api.ProjectWorkRecallSource, error) {
	result := &api.ProjectWorkRecallSource{Origin: origin, TurnID: source.ID, Status: "unavailable", Messages: []api.ProjectWorkRecallMessage{}}
	if source.ID == "" {
		return result, nil
	}
	limit, before := 2, ""
	if q.ReadSource {
		limit, before = q.Limit, q.BeforeMessageID
	}
	messages, next, err := recallMessagePage(ctx, tx, work.ParentConversationID, source.ID, source.MessageID, before, limit)
	if err != nil {
		return result, err
	}
	result.Messages, result.BeforeMessageID = messages, next
	if len(messages) > 0 {
		result.Status = "available"
	}
	return result, nil
}

const recallMessageProjection = `SELECT m.id,m.conversation,COALESCE(json_extract(m.document,'$.turnId'),''),
 COALESCE(json_extract(m.document,'$.role'),''),substr(COALESCE(json_extract(m.document,'$.text'),''),?+1,?),
 length(COALESCE(json_extract(m.document,'$.text'),'')) FROM messages m `

func recallMessageFilter(conversation, source, sourceMessage string) (string, []any) {
	filter := `WHERE m.conversation=? AND json_extract(m.document,'$.deliveredAt') IS NOT NULL `
	args := []any{conversation}
	if source != "" {
		filter += `AND ((json_extract(m.document,'$.turnId')=? AND COALESCE(json_extract(m.document,'$.action'),'') NOT IN ('main_input','main_input_reply') AND ?=(SELECT json_extract(t.document,'$.messageId') FROM turns t WHERE t.id=? AND t.conversation=?))
 OR m.id=? OR (json_extract(m.document,'$.turnId')=? AND json_extract(m.document,'$.action')='main_input_reply' AND EXISTS(SELECT 1 FROM main_inputs i WHERE i.conversation=m.conversation AND i.id=json_extract(m.document,'$.inputId') AND json_extract(i.document,'$.messageId')=?))) `
		args = append(args, source, sourceMessage, source, conversation, sourceMessage, source, sourceMessage)
	}
	return filter, args
}

// recallMessagePage 在 SQL 端只读 limit+1 个片段，不读取正文以外的事件或 Turn 列表。
func recallMessagePage(ctx context.Context, tx *sql.Tx, conversation, source, sourceMessage, before string, limit int) ([]api.ProjectWorkRecallMessage, string, error) {
	filter, args := recallMessageFilter(conversation, source, sourceMessage)
	if before != "" {
		var ordinal int64
		if err := tx.QueryRowContext(ctx, `SELECT m.ordinal FROM messages m `+filter+`AND m.id=?`, append(args, before)...).Scan(&ordinal); err != nil {
			return nil, "", recallMessageError(err)
		}
		filter += `AND (m.ordinal,m.id)<(?,?) `
		args = append(args, ordinal, before)
	}
	args = append([]any{0, api.ProjectWorkRecallTextLimit}, args...)
	rows, err := tx.QueryContext(ctx, recallMessageProjection+filter+`ORDER BY m.ordinal DESC,m.id DESC LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = rows.Close() }()
	items := []api.ProjectWorkRecallMessage{}
	for rows.Next() {
		message, err := readRecallMessage(rows, 0)
		if err != nil {
			return nil, "", err
		}
		items = append(items, message)
	}
	next := ""
	if len(items) > limit {
		items = items[:limit]
		next = items[len(items)-1].ID
	}
	for left, right := 0, len(items)-1; left < right; left, right = left+1, right-1 {
		items[left], items[right] = items[right], items[left]
	}
	return items, next, rows.Err()
}

func readRecallMessage(row interface{ Scan(...any) error }, offset int) (api.ProjectWorkRecallMessage, error) {
	var message api.ProjectWorkRecallMessage
	var length int
	err := row.Scan(&message.ID, &message.ConversationID, &message.TurnID, &message.Role, &message.Text, &length)
	if err != nil {
		return message, recallMessageError(err)
	}
	if offset > length {
		return message, ErrInvalid
	}
	message.TextOffset = offset
	message.TextTruncated = length > offset+api.ProjectWorkRecallTextLimit
	if message.TextTruncated {
		message.NextTextOffset = offset + api.ProjectWorkRecallTextLimit
	}
	return message, nil
}

func recallMessageError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func recallSelectedMessage(ctx context.Context, tx *sql.Tx, q api.ProjectWorkRecallRequest, work api.ProjectWorkRecallThread, source api.Turn) (api.ProjectWorkRecallMessage, error) {
	filter, args := recallMessageFilter(work.ID, "", "")
	if q.ReadSource {
		if source.ID == "" {
			return api.ProjectWorkRecallMessage{}, ErrNotFound
		}
		filter, args = recallMessageFilter(work.ParentConversationID, source.ID, source.MessageID)
	}
	args = append([]any{q.TextOffset, api.ProjectWorkRecallTextLimit}, args...)
	row := tx.QueryRowContext(ctx, recallMessageProjection+filter+`AND m.id=?`, append(args, q.MessageID)...)
	return readRecallMessage(row, q.TextOffset)
}
