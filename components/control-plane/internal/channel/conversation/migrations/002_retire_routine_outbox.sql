-- 助手例行任务已退役。尚未发送的例行任务通知和 !routines 回复不再发送：
-- 把它们转入死信，保留行用于审计。重复执行时没有符合条件的行。
UPDATE lark_channel_outbox
SET state = 'dead_letter', dead_lettered_at = now(), updated_at = now(),
    lease_owner = '', lease_token = '', lease_until = NULL,
    last_error = 'assistant routines are retired'
WHERE kind IN ('routine.completed', 'routine.list') AND state IN ('queued', 'leased');
