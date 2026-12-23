package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// recallTurnsSQL 在数据库内按 UTC 秒、完整纳秒和 ID 构造稳定键，避免 RFC3339
// 可变小数位或时区造成字符串错序，也避免 julianday 丢失纳秒精度。
const recallTurnsSQL = `WITH candidates AS (
 SELECT t.id,t.document turn_document,c.document conversation_document,m.document message_document,
 json_extract(t.document,'$.createdAt') created
 FROM turns t JOIN conversations c ON c.id=t.conversation
 LEFT JOIN messages m ON m.id=json_extract(t.document,'$.messageId') AND m.conversation=t.conversation
 WHERE c.workspace=? AND c.deleted=0 AND json_extract(c.document,'$.userId')=?
), keyed AS (
 SELECT *,strftime('%Y-%m-%dT%H:%M:%S',substr(created,1,19)||
 CASE WHEN substr(created,-1)='Z' THEN 'Z' ELSE substr(created,-6) END)||'.'||
 CASE WHEN substr(created,20,1)='.' THEN
 substr(substr(created,21,length(created)-20-CASE WHEN substr(created,-1)='Z' THEN 1 ELSE 6 END)||'000000000',1,9)
 ELSE '000000000' END sort_key FROM candidates
)
SELECT id,turn_document,conversation_document,message_document FROM keyed
WHERE (?='' OR sort_key<? OR (sort_key=? AND id<?))
ORDER BY sort_key DESC,id DESC LIMIT ?`

// ListRecallTurns 只读当前 owner/workspace 中已持久化、冻结指定员工身份的轮次。
// 每次至多扫描 limit（默认 10、最大 20）个候选，再读一项判断续页；权限过滤可产生
// Items=[] 且 HasMore=true。此时必须继续 NextCursor，不能以空页推断没有历史。
func (s *Store) ListRecallTurns(ctx context.Context, query api.RecallTurnQuery) (api.RecallTurnPage, error) {
	page := api.RecallTurnPage{Items: []api.RecallTurn{}}
	cursor, limit, err := recallQueryBoundary(query)
	if err != nil {
		return page, err
	}
	query.Limit = limit
	key := ""
	if !cursor.CreatedAt.IsZero() {
		key = cursor.CreatedAt.UTC().Format("2006-01-02T15:04:05.000000000")
	}
	rows, err := s.db.QueryContext(ctx, recallTurnsSQL, query.WorkspaceID, s.owner, key, key, key, cursor.TurnID, limit+1)
	if err != nil {
		return page, err
	}
	defer func() { _ = rows.Close() }()
	return s.scanRecallTurns(query, rows)
}

func recallQueryBoundary(query api.RecallTurnQuery) (api.RecallTurnCursor, int, error) {
	if !validID(query.WorkspaceID) || !validID(query.EmployeeID) || query.Limit < 0 || query.Limit > 20 {
		return api.RecallTurnCursor{}, 0, ErrInvalid
	}
	cursor, err := api.ParseRecallTurnCursor(query.Cursor)
	if err != nil {
		return cursor, 0, ErrInvalid
	}
	if query.Limit == 0 {
		query.Limit = 10
	}
	return cursor, query.Limit, nil
}

func (s *Store) scanRecallTurns(query api.RecallTurnQuery, rows *sql.Rows) (api.RecallTurnPage, error) {
	page := api.RecallTurnPage{Items: []api.RecallTurn{}}
	var err error
	count := 0
	for rows.Next() {
		var id string
		var turnJSON, conversationJSON, messageJSON []byte
		if err = rows.Scan(&id, &turnJSON, &conversationJSON, &messageJSON); err != nil {
			return page, err
		}
		if count == query.Limit {
			page.HasMore = true
			break
		}
		item, next, e := s.recallTurn(query, id, turnJSON, conversationJSON, messageJSON)
		if e != nil {
			return page, e
		}
		page.NextCursor = api.FormatRecallTurnCursor(next)
		count++
		if item != nil {
			page.Items = append(page.Items, *item)
		}
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if !page.HasMore {
		page.NextCursor = ""
	}
	return page, nil
}

// recallTurn 使用同一 Turn 冻结的身份及 MessageID，不以标题、当前配置或时间邻近补造关联。
func (s *Store) recallTurn(query api.RecallTurnQuery, id string, turnJSON, conversationJSON, messageJSON []byte) (*api.RecallTurn, api.RecallTurnCursor, error) {
	var turn api.Turn
	var conversation api.Conversation
	var message api.Message
	if decodeRecallRecords(id, turnJSON, conversationJSON, &turn, &conversation) != nil {
		return nil, api.RecallTurnCursor{}, ErrInvalid
	}
	next := api.RecallTurnCursor{CreatedAt: turn.CreatedAt, TurnID: turn.ID}
	if !s.recallScopeMatches(query, turn, conversation) {
		return nil, next, nil
	}
	if !recallEmployeeIdentity(turn.Instructions, query.EmployeeID) {
		return nil, next, nil
	}
	if len(messageJSON) == 0 || json.Unmarshal(messageJSON, &message) != nil {
		return nil, next, ErrInvalid
	}
	if message.Role != "user" {
		return nil, next, nil
	}
	if message.ID != turn.MessageID || message.ConversationID != conversation.ID || turn.ConversationID != conversation.ID {
		return nil, next, ErrInvalid
	}
	result := &api.RecallTurn{WorkspaceID: query.WorkspaceID, ProjectID: conversation.ProjectID,
		ConversationID: conversation.ID, ThreadID: conversation.ThreadID, TurnID: turn.ID,
		Query: message.Text, CreatedAt: turn.CreatedAt, PersonalMemorySnapshotID: turn.PersonalMemorySnapshotID,
		PersonalMemorySnapshotSHA256: turn.PersonalMemorySnapshotSHA256,
		Sources:                      api.RecallInstructionSources(turn.Instructions.Sources)}
	return result, next, nil
}

func decodeRecallRecords(id string, turnJSON, conversationJSON []byte, turn *api.Turn, conversation *api.Conversation) error {
	if json.Unmarshal(turnJSON, turn) != nil || json.Unmarshal(conversationJSON, conversation) != nil || turn.ID != id || turn.CreatedAt.IsZero() {
		return ErrInvalid
	}
	return nil
}

func (s *Store) recallScopeMatches(query api.RecallTurnQuery, turn api.Turn, conversation api.Conversation) bool {
	return turn.UserID == s.owner && conversation.UserID == s.owner && turn.WorkspaceID == query.WorkspaceID && conversation.WorkspaceID == query.WorkspaceID && conversation.Type == "agent_session"
}

func recallEmployeeIdentity(snapshot *api.InstructionSnapshot, employee string) bool {
	if snapshot == nil {
		return false
	}
	for _, source := range snapshot.Sources {
		if source.Kind == "employee_identity" && source.Enabled && source.ID == employee {
			return true
		}
	}
	return false
}

func (s *Store) recallTurnsOperation(ctx context.Context, request api.Request) (api.RecallTurnPage, error) {
	var query api.RecallTurnQuery
	if json.Unmarshal(request.Value, &query) != nil || query.WorkspaceID != request.WorkspaceID {
		return api.RecallTurnPage{}, ErrInvalid
	}
	return s.ListRecallTurns(ctx, query)
}
