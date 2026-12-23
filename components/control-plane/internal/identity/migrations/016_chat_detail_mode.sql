ALTER TABLE account_profiles ADD COLUMN IF NOT EXISTS chat_detail_mode text NOT NULL DEFAULT 'default' CHECK (chat_detail_mode IN ('default','verbose'));
