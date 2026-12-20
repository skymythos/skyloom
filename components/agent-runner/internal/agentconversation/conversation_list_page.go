package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const conversationListPageSQL = `WITH scoped AS MATERIALIZED (
	SELECT id,fusion_conversation_list_time(document) AS updated
	FROM conversations WHERE workspace=? AND deleted=0
	AND id NOT IN (SELECT value FROM json_each(?) WHERE type='text')
), totals AS (
	SELECT count(*) AS total,count(*) FILTER (WHERE updated IS NULL) AS invalid FROM scoped
), page AS MATERIALIZED (
	SELECT id,updated FROM scoped ORDER BY updated DESC,id LIMIT ? OFFSET ?
)
SELECT c.document,
	CASE WHEN p.id IS NOT NULL THEN (SELECT count(*) FROM turns t WHERE t.conversation=p.id AND t.status='running') ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN (SELECT count(*) FROM turns t WHERE t.conversation=p.id AND t.status='queued') ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN COALESCE((SELECT t.status FROM turns t WHERE t.conversation=p.id ORDER BY t.ordinal DESC, t.id DESC LIMIT 1),'') ELSE '' END,
	CASE WHEN p.id IS NOT NULL THEN (
		EXISTS(SELECT 1 FROM user_questions uq WHERE uq.conversation=p.id AND uq.state='pending')
		OR EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=p.id AND cb.kind='member' AND json_extract(cb.document,'$.status')='input_required')
	) ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN (
		EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=p.id AND cb.kind IN ('proposal','recommendation') AND json_extract(cb.document,'$.status')='pending')
		OR EXISTS(SELECT 1 FROM permission_requests pr WHERE pr.conversation=p.id AND pr.state='pending')
	) ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=p.id AND cb.kind='member' AND json_extract(cb.document,'$.status')='working') ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN
		COALESCE((SELECT CAST(json_extract(m.document,'$.text') AS TEXT)
			FROM messages m
			WHERE m.conversation=p.id AND COALESCE(trim(CAST(json_extract(m.document,'$.text') AS TEXT)),'')<>''
			ORDER BY m.ordinal DESC LIMIT 1), '')
	ELSE '' END,
	t.total,t.invalid FROM totals t LEFT JOIN page p ON t.invalid=0
	LEFT JOIN conversations c ON c.id=p.id ORDER BY p.updated DESC,p.id`

const conversationListArchivedPageSQL = `WITH scoped AS MATERIALIZED (
	SELECT id,fusion_conversation_list_time(document) AS updated
	FROM conversations WHERE workspace=? AND deleted=0
	AND COALESCE(json_extract(document,'$.archived'),0)=?
	AND id NOT IN (SELECT value FROM json_each(?) WHERE type='text')
), totals AS (
	SELECT count(*) AS total,count(*) FILTER (WHERE updated IS NULL) AS invalid FROM scoped
), page AS MATERIALIZED (
	SELECT id,updated FROM scoped ORDER BY updated DESC,id LIMIT ? OFFSET ?
)
SELECT c.document,
	CASE WHEN p.id IS NOT NULL THEN (SELECT count(*) FROM turns t WHERE t.conversation=p.id AND t.status='running') ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN (SELECT count(*) FROM turns t WHERE t.conversation=p.id AND t.status='queued') ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN COALESCE((SELECT t.status FROM turns t WHERE t.conversation=p.id ORDER BY t.ordinal DESC, t.id DESC LIMIT 1),'') ELSE '' END,
	CASE WHEN p.id IS NOT NULL THEN (
		EXISTS(SELECT 1 FROM user_questions uq WHERE uq.conversation=p.id AND uq.state='pending')
		OR EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=p.id AND cb.kind='member' AND json_extract(cb.document,'$.status')='input_required')
	) ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN (
		EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=p.id AND cb.kind IN ('proposal','recommendation') AND json_extract(cb.document,'$.status')='pending')
		OR EXISTS(SELECT 1 FROM permission_requests pr WHERE pr.conversation=p.id AND pr.state='pending')
	) ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=p.id AND cb.kind='member' AND json_extract(cb.document,'$.status')='working') ELSE 0 END,
	CASE WHEN p.id IS NOT NULL THEN
		COALESCE((SELECT CAST(json_extract(m.document,'$.text') AS TEXT)
			FROM messages m
			WHERE m.conversation=p.id AND COALESCE(trim(CAST(json_extract(m.document,'$.text') AS TEXT)),'')<>''
			ORDER BY m.ordinal DESC LIMIT 1), '')
	ELSE '' END,
	t.total,t.invalid FROM totals t LEFT JOIN page p ON t.invalid=0
	LEFT JOIN conversations c ON c.id=p.id ORDER BY p.updated DESC,p.id`

// ListPage 在同一快照中计数和取页，仅为本页计算运行数；隐藏会话先过滤再计数。
func (s *Store) ListPage(ctx context.Context, workspace string, query api.ConversationListQuery) (api.ConversationListPage, error) {
	if !validID(workspace) || !query.Valid() {
		return api.ConversationListPage{}, ErrInvalid
	}
	ids := query.ExcludedIDs
	if ids == nil {
		ids = []string{}
	}
	excluded, err := json.Marshal(ids)
	if err != nil {
		return api.ConversationListPage{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.ConversationListPage{}, err
	}
	defer func() { _ = tx.Rollback() }()
	// 内层先定页，避免为排序前的整个目录逐条查询 running Turn。
	var rows *sql.Rows
	if query.Archived == nil {
		rows, err = tx.QueryContext(ctx, conversationListPageSQL, workspace, string(excluded), query.Limit, query.Offset)
	} else {
		archivedFlag := 0
		if *query.Archived {
			archivedFlag = 1
		}
		rows, err = tx.QueryContext(ctx, conversationListArchivedPageSQL, workspace, archivedFlag, string(excluded), query.Limit, query.Offset)
	}
	if err != nil {
		return api.ConversationListPage{}, err
	}
	page, err := scanConversationPage(rows)
	if err != nil {
		return page, err
	}
	return page, tx.Commit()
}

func scanConversationPage(rows *sql.Rows) (api.ConversationListPage, error) {
	defer func() { _ = rows.Close() }()
	page := api.ConversationListPage{Items: []api.Conversation{}}
	for rows.Next() {
		var data []byte
		var item api.Conversation
		var proj conversationStatusProjection
		var waiting, approval, working, invalid int
		var preview string
		if err := rows.Scan(&data, &proj.running, &proj.queued, &proj.lastTurnStatus, &waiting, &approval, &working, &preview, &page.Total, &invalid); err != nil {
			return page, err
		}
		if invalid > 0 {
			return page, ErrInvalid
		}
		if data == nil {
			continue
		}
		if err := json.Unmarshal(data, &item); err != nil {
			return page, ErrInvalid
		}
		proj.waitingInput = waiting > 0
		proj.awaitingApproval = approval > 0
		proj.memberWorking = working > 0
		proj.apply(&item)
		item.LastMessagePreview = trimConversationPreview(preview)
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}
