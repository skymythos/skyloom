-- Service users are non-login identities owned by an Agent Cowork. They reuse
-- the users table so Conversation, Turn and IM Bot rows keep their existing
-- users(id) foreign keys, but they never hold a password, session or
-- IdentityLink. Replay-safe: Migrate runs on every boot.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'human';
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'users_kind_check' AND conrelid = 'users'::regclass
    ) THEN
        ALTER TABLE users ADD CONSTRAINT users_kind_check CHECK (kind IN ('human','service'));
    END IF;
END $$;
CREATE INDEX IF NOT EXISTS users_service_kind_idx ON users(kind) WHERE kind = 'service';
