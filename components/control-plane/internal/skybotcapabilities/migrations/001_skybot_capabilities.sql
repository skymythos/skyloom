CREATE TABLE IF NOT EXISTS skybot_capability_revisions (
	user_id TEXT PRIMARY KEY,
	revision BIGINT NOT NULL CHECK (revision >= 0),
	updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS skybot_installed_capabilities (
	user_id TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('skill', 'mcp')),
	capability_id TEXT NOT NULL,
	source_type TEXT NOT NULL CHECK (source_type IN ('asset', 'capability')),
	origin_workspace_id TEXT NOT NULL DEFAULT '',
	enabled BOOLEAN NOT NULL DEFAULT TRUE,
	installed_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (user_id, kind, capability_id)
);

CREATE INDEX IF NOT EXISTS skybot_installed_capabilities_user_idx
	ON skybot_installed_capabilities (user_id, installed_at, kind, capability_id);
