ALTER TABLE users ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0);

CREATE TABLE IF NOT EXISTS account_profiles (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    display_name text NOT NULL,
    title text NOT NULL DEFAULT '',
    department text NOT NULL DEFAULT '',
    employee_id text NOT NULL DEFAULT '',
    manager text NOT NULL DEFAULT '',
    timezone text NOT NULL DEFAULT 'Asia/Shanghai',
    language text NOT NULL DEFAULT 'zh-CN' CHECK (language IN ('zh-CN','en')),
    theme text NOT NULL DEFAULT 'light' CHECK (theme IN ('light','dark','system')),
    task_notifications boolean NOT NULL DEFAULT true,
    approval_notifications boolean NOT NULL DEFAULT true,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL
);
