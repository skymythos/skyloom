ALTER TABLE user_personal_development_environments
    ADD COLUMN IF NOT EXISTS cpu_limit_millis integer NOT NULL DEFAULT 0 CHECK (cpu_limit_millis = 0 OR cpu_limit_millis >= cpu_millis);
ALTER TABLE user_personal_development_environments
    ADD COLUMN IF NOT EXISTS memory_limit_mib integer NOT NULL DEFAULT 0 CHECK (memory_limit_mib = 0 OR memory_limit_mib >= memory_mib);
