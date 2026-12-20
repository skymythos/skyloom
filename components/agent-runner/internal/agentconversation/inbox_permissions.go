package agentconversation

import (
	"context"
	"encoding/json"
	"strings"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// inboxTimeSQL 将 Go 的 RFC3339Nano UTC 时间转成整数纳秒，避免小数位数不同导致字符串排序错误。
func inboxTimeSQL(value string) string {
	// RFC3339 后缀只有 Z 或 ±HH:MM；先剥离后缀，纯数字小数补足 9 位。
	suffix := `(CASE WHEN substr(` + value + `,-1)='Z' THEN 1 ELSE 6 END)`
	seconds := `CAST(strftime('%s',substr(` + value + `,1,19)||substr(` + value + `,-` + suffix + `)) AS INTEGER)`
	fraction := `CASE WHEN substr(` + value + `,20,1)='.' THEN CAST(substr(substr(` + value + `,21,length(` + value + `)-20-` + suffix + `)||'000000000',1,9) AS INTEGER) ELSE 0 END`
	return `(` + seconds + `*1000000000+` + fraction + `)`
}

func inboxPermissionsQuery(workspace string, q api.InboxQuery) (string, []any) {
	key := `'skybot-permission:'||e.cursor`
	created := inboxTimeSQL(`json_extract(e.document,'$.occurredAt')`)
	active := `t.ordinal=(SELECT max(latest.ordinal) FROM turns latest WHERE latest.conversation=c.id) AND (t.status='running' OR (t.status='failed' AND json_extract(t.document,'$.failureCode')='permission_interrupted')) AND NOT EXISTS(SELECT 1 FROM events resolved WHERE resolved.turn=e.turn AND resolved.sequence>e.sequence AND json_extract(resolved.document,'$.type')='agent.acp' AND json_extract(resolved.document,'$.data.kind') IN ('permission','permission_resolved') AND json_extract(resolved.document,'$.data.permission.id')=json_extract(e.document,'$.data.permission.id'))`
	stmt := `SELECT ` + key + `,e.document,c.document,(SELECT latest.document FROM turns latest WHERE latest.conversation=c.id ORDER BY latest.ordinal DESC LIMIT 1),(` + active + `) FROM events e JOIN turns t ON t.id=e.turn JOIN conversations c ON c.id=e.conversation WHERE c.workspace=? AND c.deleted=0 AND json_extract(e.document,'$.type')='agent.acp' AND json_extract(e.document,'$.data.kind')='permission'`
	args := []any{workspace}
	if len(q.ItemIDs) > 0 {
		stmt += ` AND (` + key + `) IN (` + strings.TrimSuffix(strings.Repeat("?,", len(q.ItemIDs)), ",") + ")"
		for _, id := range q.ItemIDs {
			args = append(args, id)
		}
	} else {
		stmt += ` AND (` + active + `)`
		if q.Before != nil {
			stmt += ` AND (` + created + ` < ? OR (` + created + ` = ? AND (` + key + `) < ?))`
			args = append(args, q.Before.CreatedAt.UnixNano(), q.Before.CreatedAt.UnixNano(), q.Before.ID)
		}
	}
	limit := q.Limit + 1
	if len(q.ItemIDs) > 0 {
		limit = len(q.ItemIDs)
	}
	args = append(args, limit)
	stmt = strings.Join([]string{stmt, ` ORDER BY `, created, ` DESC,(`, key, `) DESC LIMIT ?`}, "")
	return stmt, args
}

func (s *Store) inboxPermissions(ctx context.Context, workspace string, q api.InboxQuery) ([]api.InboxItem, error) {
	stmt, args := inboxPermissionsQuery(workspace, q)
	rows, err := s.db.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []api.InboxItem{}
	for rows.Next() {
		var eventRaw, conversationRaw, latestRaw []byte
		var active bool
		var itemID string
		if err = rows.Scan(&itemID, &eventRaw, &conversationRaw, &latestRaw, &active); err != nil {
			return nil, err
		}
		item, err := s.inboxPermissionItem(workspace, itemID, eventRaw, conversationRaw, latestRaw, active)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) inboxPermissionItem(workspace, itemID string, eventRaw, conversationRaw, latestRaw []byte, active bool) (api.InboxItem, error) {
	var event api.Event
	conversation, latest, err := s.inboxConversationState(workspace, conversationRaw, latestRaw)
	if err != nil {
		return api.InboxItem{}, err
	}
	if json.Unmarshal(eventRaw, &event) != nil {
		return api.InboxItem{}, ErrInvalid
	}
	var value native.Event
	if json.Unmarshal(event.Data, &value) != nil || value.Permission == nil || value.Permission.ID == "" {
		return api.InboxItem{}, ErrInvalid
	}
	state := "resolved"
	status := "closed"
	if active {
		state = "pending"
		status = "pending"
	}
	item := api.InboxItem{Source: "skybot", Kind: "authorization", State: state, Title: conversation.Title, Summary: value.Permission.Title, CreatedAt: event.OccurredAt, SourceStatus: status, Permission: value.Permission, SourceRef: api.InboxSourceRef{ResourceID: value.Permission.ID, ConversationID: conversation.ID, TurnID: event.TurnID}, Followup: api.InboxFollowup{TurnID: latest.ID, Status: latest.Status, Revision: latest.Revision, FailureCode: latest.FailureCode, FailureMessage: latest.FailureMessage}}
	item.ID = itemID
	return item, nil
}
