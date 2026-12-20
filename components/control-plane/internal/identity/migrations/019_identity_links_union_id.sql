ALTER TABLE identity_links ADD COLUMN IF NOT EXISTS external_union_id text NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS identity_links_active_external_union
    ON identity_links(
        organization_id,
        (CASE lower(provider) WHEN 'feishu' THEN 'lark' ELSE lower(provider) END),
        external_tenant_id,
        external_union_id
    )
    WHERE status = 'active' AND external_union_id <> '';
