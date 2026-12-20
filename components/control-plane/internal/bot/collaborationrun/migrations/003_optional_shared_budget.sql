-- 无共享预算是显式模式；零值仅在 none 模式合法，不代表虚构的大额额度。
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('collaboration-budget-mode-migration', 0));
ALTER TABLE collaboration_policy_versions ADD COLUMN IF NOT EXISTS budget_mode text NOT NULL DEFAULT 'hard' CHECK (budget_mode IN ('hard','none'));
ALTER TABLE collaboration_roots ADD COLUMN IF NOT EXISTS budget_mode text NOT NULL DEFAULT 'hard' CHECK (budget_mode IN ('hard','none'));
DO $$
DECLARE c record;
BEGIN
  FOR c IN SELECT conrelid::regclass AS tab, conname, pg_get_constraintdef(oid) AS def
    FROM pg_constraint WHERE contype='c' AND conrelid IN ('collaboration_policy_versions'::regclass,'collaboration_roots'::regclass)
      AND pg_get_constraintdef(oid) !~ 'budget_mode'
      AND pg_get_constraintdef(oid) ~ '(max_total_|max_continuations|root_ttl_seconds|reserve_tokens|reserve_cost_micros|window_max_|currency)'
  LOOP
    EXECUTE format('ALTER TABLE %s DROP CONSTRAINT %I',c.tab,c.conname);
    EXECUTE format('ALTER TABLE %s ADD CONSTRAINT %I CHECK (budget_mode = ''none'' OR %s)',c.tab,c.conname,substring(c.def from 7));
  END LOOP;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='collaboration_roots'::regclass AND conname='collaboration_roots_no_budget_values') THEN
    ALTER TABLE collaboration_roots ADD CONSTRAINT collaboration_roots_no_budget_values CHECK (budget_mode <> 'none' OR (max_total_delegations=0 AND max_continuations=0 AND max_total_tokens=0 AND max_total_cost_micros=0 AND currency='' AND root_ttl_seconds=0 AND reserve_tokens=0 AND reserve_cost_micros=0 AND window_max_roots=0 AND window_max_delegations=0 AND window_max_tokens=0 AND window_max_cost_micros=0 AND reserved_tokens=0 AND reserved_cost_micros=0 AND settled_tokens=0 AND settled_cost_micros=0 AND overage_tokens=0 AND overage_cost_micros=0));
    ALTER TABLE collaboration_policy_versions ADD CONSTRAINT collaboration_policy_no_budget_values CHECK (budget_mode <> 'none' OR (max_total_delegations=0 AND max_continuations=0 AND max_total_tokens=0 AND max_total_cost_micros=0 AND currency='' AND root_ttl_seconds=0 AND reserve_tokens=0 AND reserve_cost_micros=0 AND window_max_roots=0 AND window_max_delegations=0 AND window_max_tokens=0 AND window_max_cost_micros=0));
  END IF;
END $$;
COMMIT;
