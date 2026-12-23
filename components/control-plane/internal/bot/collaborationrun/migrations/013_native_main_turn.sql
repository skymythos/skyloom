ALTER TABLE collaboration_coordinator_activations ADD COLUMN IF NOT EXISTS native_turn_id text NOT NULL DEFAULT '';
ALTER TABLE collaboration_coordinator_activations ADD COLUMN IF NOT EXISTS requirement_revision bigint NOT NULL DEFAULT 1 CHECK(requirement_revision>0);
CREATE INDEX IF NOT EXISTS collaboration_native_main_turn ON collaboration_coordinator_activations(root_id,native_turn_id) WHERE native_turn_id<>'';
DROP INDEX IF EXISTS collaboration_coordinator_initial;
CREATE UNIQUE INDEX IF NOT EXISTS collaboration_coordinator_initial ON collaboration_coordinator_activations(root_id) WHERE continuation_id IS NULL AND native_turn_id='';
CREATE UNIQUE INDEX IF NOT EXISTS collaboration_native_main_identity ON collaboration_coordinator_activations(root_id,native_turn_id) WHERE native_turn_id<>'';
