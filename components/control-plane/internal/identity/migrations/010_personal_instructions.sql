CREATE TABLE IF NOT EXISTS personal_instructions (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    text text NOT NULL,
    enabled boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS personal_instruction_versions (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    revision bigint NOT NULL CHECK (revision > 0),
    text text NOT NULL,
    enabled boolean NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, revision)
);
