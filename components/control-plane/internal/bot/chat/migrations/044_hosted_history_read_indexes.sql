CREATE INDEX IF NOT EXISTS workspace_agent_events_history_type_idx
    ON workspace_agent_events (turn_id, type, event_id);

CREATE INDEX IF NOT EXISTS workspace_agent_events_usage_history_idx
    ON workspace_agent_events (turn_id, event_id)
    WHERE type='runtime.usage'
       OR (type='agent.acp' AND payload->>'kind'='tool' AND jsonb_typeof(payload->'mcp')='object')
       OR (type='agent.acp' AND payload->>'kind'='failed'
           AND payload->>'errorCode'='cancelled' AND payload->>'status'='cancelled');

CREATE INDEX IF NOT EXISTS workspace_agent_events_context_history_idx
    ON workspace_agent_events (turn_id, event_id DESC)
    WHERE jsonb_typeof(payload->'contextUsage')='object'
      AND (type='turn.succeeded' OR (type='agent.acp' AND payload->>'kind'='usage'));
