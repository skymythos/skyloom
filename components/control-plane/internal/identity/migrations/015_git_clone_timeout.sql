ALTER TABLE account_profiles ADD COLUMN IF NOT EXISTS git_clone_timeout_minutes integer NOT NULL DEFAULT 0 CHECK (git_clone_timeout_minutes BETWEEN 0 AND 1440);
