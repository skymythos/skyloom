BEGIN;
ALTER TABLE task_employee_learning_refs ADD COLUMN IF NOT EXISTS failure_code text NOT NULL DEFAULT '';
ALTER TABLE task_employee_learning_refs DROP CONSTRAINT IF EXISTS task_employee_learning_refs_state_check;
ALTER TABLE task_employee_learning_refs ADD CONSTRAINT task_employee_learning_refs_state_check
    CHECK (state IN ('pending','leased','succeeded','credentials_required'));
COMMIT;
