-- 旧准入记录没有执行证明，保留记录但禁止它们开始新执行。
ALTER TABLE collaboration_delegations ADD COLUMN IF NOT EXISTS enforcement jsonb;
