package workspaceagent

import (
	"context"
	"encoding/json"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"time"
)

// ListRecallTurns 对 hosted 权威表做有界 keyset 扫描，不扫描公开会话目录。
func (r *PostgresRepository) ListRecallTurns(ctx context.Context, user string, q api.RecallTurnQuery) (api.RecallTurnPage, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	if err := validRecallQuery(user, q); err != nil {
		return api.RecallTurnPage{}, err
	}
	if r == nil || r.pool == nil {
		return api.RecallTurnPage{}, ErrCapabilityUnavailable
	}
	cursor, _ := api.ParseRecallTurnCursor(q.Cursor)
	rows, err := r.pool.Query(ctx, `SELECT t.id,t.conversation_id,t.created_at,t.personal_memory_snapshot_id,t.personal_memory_snapshot_sha256,t.instructions,m.text
 FROM workspace_agent_turns t JOIN workspace_chat_conversations c ON c.id=t.conversation_id
 JOIN workspace_chat_messages m ON m.id=t.message_id
 WHERE t.user_id=$1 AND c.user_id=$1 AND t.workspace_id=$2 AND c.workspace_id=$2 AND c.deleted_at IS NULL
 AND ($3::timestamptz IS NULL OR (t.created_at,t.id)<($3,$4) OR ($5 AND t.created_at=$3))
 ORDER BY t.created_at DESC,t.id DESC LIMIT $6`, user, q.WorkspaceID, optionalCursorTime(cursor), cursor.TurnID, cursor.CreatedAt.Nanosecond()%1000 != 0, q.Limit+1)
	if err != nil {
		return api.RecallTurnPage{}, err
	}
	defer rows.Close()
	items := []api.RecallTurn{}
	for rows.Next() {
		v, scanErr := scanRecallTurn(rows, q.WorkspaceID)
		if scanErr != nil {
			return api.RecallTurnPage{}, scanErr
		}

		items = append(items, v)
	}
	if err = rows.Err(); err != nil {
		return api.RecallTurnPage{}, err
	}
	return recallPage(items, q), nil
}
func optionalCursorTime(v api.RecallTurnCursor) any {
	if v.CreatedAt.IsZero() {
		return nil
	}
	// PostgreSQL 只有微秒精度；纳秒游标的同微秒行仍全部严格更旧。
	return v.CreatedAt.Truncate(time.Microsecond)
}

func scanRecallTurn(row scanner, workspace string) (api.RecallTurn, error) {
	v := api.RecallTurn{WorkspaceID: workspace}
	var raw []byte
	if err := row.Scan(&v.TurnID, &v.ConversationID, &v.CreatedAt, &v.PersonalMemorySnapshotID, &v.PersonalMemorySnapshotSHA256, &raw, &v.Query); err != nil {
		return v, err
	}
	v.Query = assistantMessageBody(v.Query)
	var snapshot *api.InstructionSnapshot
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &snapshot); err != nil {
			return v, err
		}
	}
	if snapshot != nil {
		v.Sources = api.RecallInstructionSources(snapshot.Sources)
	}
	return v, nil
}
