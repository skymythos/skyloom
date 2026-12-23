package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 只从SQLite提取投影所需字段，避免把工具输出和累计正文带入用量恢复路径。
// 不提前合并状态：CP现有EventID去重、首次终态和取消转换仍是同一权威算法。
const historyUsageEventsSQL = `SELECT json_object('cursor',cursor,'turnId',turn,'sequence',sequence,
 'type',json_extract(document,'$.type'),'occurredAt',json_extract(document,'$.occurredAt'),
 'data',CASE json_extract(document,'$.type') WHEN 'runtime.usage' THEN json_object(
  'schemaVersion',json_extract(document,'$.data.schemaVersion'),'eventId',json_extract(document,'$.data.eventId'),
  'kind',json_extract(document,'$.data.kind'),'id',json_extract(document,'$.data.id'),
  'name',json_extract(document,'$.data.name'),'version',json_extract(document,'$.data.version'),
  'callId',json_extract(document,'$.data.callId'),'status',json_extract(document,'$.data.status'))
 ELSE json_object('kind',json_extract(document,'$.data.kind'),'toolId',json_extract(document,'$.data.toolId'),
  'status',json_extract(document,'$.data.status'),'errorCode',json_extract(document,'$.data.errorCode'),
  'mcp',json_extract(document,'$.data.mcp')) END)
 FROM events WHERE cursor IN (
 SELECT cursor FROM events WHERE conversation=?1 AND json_valid(document) AND json_extract(document,'$.type')='runtime.usage'
 UNION ALL SELECT cursor FROM events WHERE conversation=?1 AND json_valid(document) AND json_extract(document,'$.type')='agent.acp'
 AND json_extract(document,'$.data.kind')='tool' AND json_type(document,'$.data.mcp')='object'
 UNION ALL SELECT cursor FROM events WHERE conversation=?1 AND json_valid(document) AND json_extract(document,'$.type')='agent.acp'
 AND json_extract(document,'$.data.kind')='failed' AND json_extract(document,'$.data.errorCode')='cancelled'
 AND json_extract(document,'$.data.status')='cancelled') ORDER BY cursor`

const historyContextUsageSQL = `SELECT json_extract(document,'$.data.contextUsage'),json_extract(document,'$.occurredAt')
 FROM events WHERE cursor IN (
 SELECT cursor FROM events WHERE conversation=?1 AND json_valid(document) AND json_extract(document,'$.type')='turn.succeeded'
 UNION ALL SELECT cursor FROM events WHERE conversation=?1 AND json_valid(document) AND json_extract(document,'$.type')='agent.acp'
 AND json_extract(document,'$.data.kind')='usage') AND json_type(document,'$.data.contextUsage')='object' ORDER BY cursor DESC`

const historyUsageTurnsSQL = `SELECT json_object('id',id,'status',status,
 'mcpSelection',json_extract(document,'$.mcpSelection'),
 'instructions',CASE WHEN json_type(document,'$.instructions')='object' THEN json_object('sources',(
  SELECT json_group_array(json_object('kind',json_extract(value,'$.kind'),'id',json_extract(value,'$.id'),
   'name',json_extract(value,'$.name'),'version',json_extract(value,'$.version'),
   'enabled',json(CASE json_extract(value,'$.enabled') WHEN 1 THEN 'true' ELSE 'false' END)))
  FROM json_each(document,'$.instructions.sources'))) ELSE NULL END)
 FROM turns WHERE conversation=? AND id IN (SELECT value FROM json_each(?)) ORDER BY ordinal,id`

func readHistoryObservations(ctx context.Context, tx *sql.Tx, conversation api.Conversation) (*api.HistoryObservations, error) {
	if err := checkEventDocuments(ctx, tx, conversation.ID, ""); err != nil {
		return nil, err
	}
	result := &api.HistoryObservations{Version: 1, Events: []api.Event{}, Turns: []api.Turn{}}
	if err := readHistoryDocuments(ctx, tx, historyUsageEventsSQL, []any{conversation.ID}, &result.Events); err != nil {
		return nil, err
	}
	turns := map[string]bool{}
	for _, event := range result.Events {
		if event.TurnID != "" {
			turns[event.TurnID] = true
		}
	}
	if err := readHistoryDocuments(ctx, tx, historyUsageTurnsSQL, []any{conversation.ID, string(encode(historyTurnIDs(turns)))}, &result.Turns); err != nil {
		return nil, err
	}
	if err := addPlatformAssistantObservation(ctx, tx, conversation, result); err != nil {
		return nil, err
	}
	usage, err := readHistoryContextUsage(ctx, tx, conversation)
	result.ContextUsage = usage
	return result, err
}

func readHistoryContextUsage(ctx context.Context, tx *sql.Tx, conversation api.Conversation) (*native.ContextUsage, error) {
	rows, err := tx.QueryContext(ctx, historyContextUsageSQL, conversation.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw, timestamp string
		if err = rows.Scan(&raw, &timestamp); err != nil {
			return nil, err
		}
		at, err := time.Parse(time.RFC3339Nano, timestamp)
		if err != nil {
			return nil, err
		}
		if conversation.ContextStartAt != nil && at.Before(*conversation.ContextStartAt) {
			continue
		}
		var usage native.ContextUsage
		if json.Unmarshal([]byte(raw), &usage) == nil {
			return &usage, nil
		}
	}
	return nil, rows.Err()
}
