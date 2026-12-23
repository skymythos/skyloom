ALTER TABLE chat_sandbox_wake_intakes
    ADD COLUMN IF NOT EXISTS channel_bot_name TEXT NOT NULL DEFAULT '';
