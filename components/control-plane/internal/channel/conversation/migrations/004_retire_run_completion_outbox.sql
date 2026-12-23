-- 只有已退役的 Agent Cowork 助手会在会话中请求编排 Run，所以 run.completed 通知不再发送：
-- 把尚未发送的行转入死信，保留行用于审计。重复执行时没有符合条件的行。
UPDATE lark_channel_outbox
SET state = 'dead_letter', dead_lettered_at = now(), updated_at = now(),
    lease_owner = '', lease_token = '', lease_until = NULL,
    last_error = 'assistant run notifications are retired'
WHERE kind = 'run.completed' AND state IN ('queued', 'leased');
