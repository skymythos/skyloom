CREATE TABLE IF NOT EXISTS marketplace_agent_role_tags (
    id TEXT PRIMARY KEY,
    label TEXT NOT NULL,
    builtin BOOLEAN NOT NULL DEFAULT FALSE,
    customized BOOLEAN NOT NULL DEFAULT FALSE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    revision BIGINT NOT NULL DEFAULT 1,
    updated_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS marketplace_agent_role_tags_label_lower_idx
    ON marketplace_agent_role_tags (LOWER(BTRIM(label)));

CREATE TABLE IF NOT EXISTS marketplace_agent_role_tags_seed (
    id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    seeded_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

WITH seed_guard AS (
    INSERT INTO marketplace_agent_role_tags_seed (id, seeded_at)
    VALUES (TRUE, NOW())
    ON CONFLICT (id) DO NOTHING
    RETURNING id
)
INSERT INTO marketplace_agent_role_tags (id, label, builtin, customized, sort_order, revision, updated_by)
SELECT v.id, v.label, TRUE, FALSE, v.sort_order, 1, 'system'
FROM seed_guard
CROSS JOIN (VALUES
    ('architect', '架构师', 10),
    ('developer', '开发工程师', 20),
    ('reviewer', '代码审查员', 30),
    ('tester', '测试工程师', 40)
) AS v(id, label, sort_order)
ON CONFLICT (id) DO NOTHING;
