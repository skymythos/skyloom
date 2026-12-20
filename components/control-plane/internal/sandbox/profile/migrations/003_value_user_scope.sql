DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='environment_config_values' AND column_name='user_id') THEN
    ALTER TABLE environment_config_values ADD COLUMN user_id text NOT NULL DEFAULT '';
    ALTER TABLE environment_config_values DROP CONSTRAINT environment_config_values_pkey;
    ALTER TABLE environment_config_values ADD PRIMARY KEY (environment_id,user_id,artifact_kind,artifact_id,key);
  END IF;
END $$;

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='environment_config_snapshot_values' AND column_name='user_id') THEN
    ALTER TABLE environment_config_snapshot_values ADD COLUMN user_id text NOT NULL DEFAULT '';
    ALTER TABLE environment_config_snapshot_values DROP CONSTRAINT environment_config_snapshot_values_pkey;
    ALTER TABLE environment_config_snapshot_values ADD PRIMARY KEY (snapshot_id,user_id,artifact_kind,artifact_id,key);
  END IF;
END $$;
