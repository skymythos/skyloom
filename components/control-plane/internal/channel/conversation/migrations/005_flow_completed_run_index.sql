-- 按 Run 查询群消息的投递状态：去重键 flow-completed:<provider>:<tenant>:<runId> 的最后一段是 Run ID。
CREATE INDEX IF NOT EXISTS lark_channel_outbox_flow_run_idx
  ON lark_channel_outbox ((substring(dedupe_key from '[^:]*$')))
  WHERE kind = 'flow.completed';
