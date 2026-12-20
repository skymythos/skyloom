package workspaceagent

import (
	"context"
	"encoding/json"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

const hostedHistoryUsageEventsSQL = `SELECT e.event_id,e.turn_id,e.sequence,e.type,
 CASE WHEN e.type='runtime.usage' THEN jsonb_build_object('schemaVersion',e.payload->'schemaVersion','eventId',e.payload->'eventId',
 'kind',e.payload->'kind','id',e.payload->'id','name',e.payload->'name','version',e.payload->'version','callId',e.payload->'callId','status',e.payload->'status')
 ELSE jsonb_build_object('kind',e.payload->'kind','toolId',e.payload->'toolId','status',e.payload->'status','errorCode',e.payload->'errorCode','mcp',e.payload->'mcp') END,e.occurred_at
 FROM workspace_agent_events e JOIN workspace_agent_turns t ON t.id=e.turn_id WHERE t.conversation_id=$1 AND
 (e.type='runtime.usage' OR (e.type='agent.acp' AND e.payload->>'kind'='tool' AND jsonb_typeof(e.payload->'mcp')='object')
 OR (e.type='agent.acp' AND e.payload->>'kind'='failed' AND e.payload->>'errorCode'='cancelled' AND e.payload->>'status'='cancelled')) ORDER BY e.event_id`

const hostedHistoryContextUsageSQL = `SELECT e.payload->'contextUsage' FROM workspace_agent_events e JOIN workspace_agent_turns t ON t.id=e.turn_id
 WHERE t.conversation_id=$1 AND ($2::timestamptz IS NULL OR e.occurred_at>=$2) AND jsonb_typeof(e.payload->'contextUsage')='object'
 AND (e.type='turn.succeeded' OR (e.type='agent.acp' AND e.payload->>'kind'='usage')) ORDER BY e.event_id DESC`

func readPGHistoryObservations(ctx context.Context, tx pgx.Tx, conversation Conversation) (*api.HistoryObservations, error) {
	result := &api.HistoryObservations{Version: 1, Events: []api.Event{}, Turns: []api.Turn{}}
	events, err := readPGHistoryEvents(ctx, tx, hostedHistoryUsageEventsSQL, conversation.ID)
	if err != nil {
		return nil, err
	}
	if err = convertLocal(events, &result.Events); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.TurnID)
	}
	if result.Turns, err = readPGHistoryUsageTurns(ctx, tx, conversation.ID, ids); err != nil {
		return nil, err
	}
	result.ContextUsage, err = readPGHistoryContextUsage(ctx, tx, conversation)
	return result, err
}

func readPGHistoryUsageTurns(ctx context.Context, tx pgx.Tx, conv string, ids []string) ([]api.Turn, error) {
	rows, err := tx.Query(ctx, `SELECT jsonb_build_object('id',id,'status',status,'mcpSelection',mcp_selection,
 'instructions',CASE WHEN jsonb_typeof(instructions)='object' THEN jsonb_build_object('sources',(SELECT jsonb_agg(jsonb_build_object(
 'kind',s->'kind','id',s->'id','name',s->'name','version',s->'version','enabled',s->'enabled')) FROM jsonb_array_elements(COALESCE(NULLIF(instructions->'sources','null'::jsonb),'[]'::jsonb)) s)) ELSE instructions END)
 FROM workspace_agent_turns WHERE conversation_id=$1 AND id=ANY($2::text[]) ORDER BY created_at,id`, conv, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	turns := []api.Turn{}
	for rows.Next() {
		var raw []byte
		var turn api.Turn
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &turn); err != nil {
			return nil, err
		}
		turns = append(turns, turn)
	}
	return turns, rows.Err()
}

func readPGHistoryContextUsage(ctx context.Context, tx pgx.Tx, conversation Conversation) (*native.ContextUsage, error) {
	rows, err := tx.Query(ctx, hostedHistoryContextUsageSQL, conversation.ID, conversation.ContextStartAt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var usage native.ContextUsage
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &usage) == nil {
			return &usage, nil
		}
	}
	return nil, rows.Err()
}
