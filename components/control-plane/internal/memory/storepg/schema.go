// Package storepg 实现基于 PostgreSQL fusion_agent_memory Schema 的零向量、零 pgvector 原生记忆存储驱动。
package storepg

import (
	"context"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// DefaultSchema 定义原生记忆体系独立的 PostgreSQL Schema 名称。
	DefaultSchema = "fusion_agent_memory"
)

var validSchemaPattern = regexp.MustCompile(`\A[a-z][a-z0-9_]{0,62}\z`)

// EnsureSchema 幂等初始化 fusion_agent_memory Schema、4 张核心表与 1 张热点访问统计表。
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool, schema string) error {
	if pool == nil {
		return fmt.Errorf("storepg pool is nil")
	}
	if schema == "" {
		schema = DefaultSchema
	}
	if !validSchemaPattern.MatchString(schema) {
		return fmt.Errorf("invalid schema name: %q", schema)
	}
	ddl := buildSchemaDDL(schema)
	_, err := pool.Exec(ctx, ddl)
	return err
}

func buildSchemaDDL(schema string) string {
	return buildDocsSchemaDDL(schema) + buildAuxSchemaDDL(schema)
}

func buildDocsSchemaDDL(schema string) string {
	return fmt.Sprintf(`
CREATE SCHEMA IF NOT EXISTS %[1]s;

CREATE TABLE IF NOT EXISTS %[1]s.fusion_memory_docs (
	id UUID PRIMARY KEY,
	owner TEXT NOT NULL,
	agent TEXT NOT NULL DEFAULT 'root',
	workspace TEXT NOT NULL DEFAULT '',
	project TEXT NOT NULL DEFAULT '',
	audience_kind TEXT NOT NULL DEFAULT 'personal',
	audience_id TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL,
	level SMALLINT NOT NULL CHECK (level IN (0, 1, 2)),
	virtual_path TEXT NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	type TEXT NOT NULL DEFAULT 'fact' CHECK (type IN ('instruction', 'fact', 'method')),
	status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('pending', 'active', 'superseded', 'compacted', 'archived', 'deleted')),
	review_state TEXT NOT NULL DEFAULT '' CHECK (review_state IN ('', 'candidate', 'approved', 'rejected')),
	trust_tier TEXT NOT NULL DEFAULT 'owner_session' CHECK (trust_tier IN ('owner_explicit', 'owner_session', 'task_evidence', 'external_untrust')),
	enabled BOOLEAN NOT NULL DEFAULT TRUE,
	pinned BOOLEAN NOT NULL DEFAULT FALSE,
	stale_suspected BOOLEAN NOT NULL DEFAULT FALSE,
	body_markdown TEXT NOT NULL DEFAULT '',
	structured_payload JSONB NOT NULL DEFAULT '{}'::jsonb,
	head_tokens TEXT NOT NULL DEFAULT '',
	body_tokens TEXT NOT NULL DEFAULT '',
	search_tsv TSVECTOR GENERATED ALWAYS AS (
		setweight(to_tsvector('simple', head_tokens), 'A') ||
		setweight(to_tsvector('simple', body_tokens), 'B')
	) STORED,
	metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
	source_ref JSONB NOT NULL DEFAULT '{}'::jsonb,
	target_doc_id UUID REFERENCES %[1]s.fusion_memory_docs(id) ON DELETE SET NULL,
	superseded_by UUID REFERENCES %[1]s.fusion_memory_docs(id) ON DELETE SET NULL,
	compacted_into UUID REFERENCES %[1]s.fusion_memory_docs(id) ON DELETE SET NULL,
	compacted_at TIMESTAMPTZ,
	last_recalled_at TIMESTAMPTZ,
	revision BIGINT NOT NULL DEFAULT 1,
	expires_at TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_fmd_scope_path_canonical
	ON %[1]s.fusion_memory_docs (owner, agent, workspace, project, audience_kind, audience_id, kind, virtual_path)
	WHERE status = 'active' AND review_state IN ('', 'approved');

CREATE INDEX IF NOT EXISTS idx_fmd_scope_level_status_updated
	ON %[1]s.fusion_memory_docs (owner, agent, workspace, project, audience_kind, audience_id, kind, level, status, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_fmd_hot_l1_recall
	ON %[1]s.fusion_memory_docs (owner, agent, workspace, project, audience_kind, audience_id, kind, updated_at DESC)
	WHERE status = 'active' AND review_state IN ('', 'approved') AND enabled = TRUE AND level = 1;

CREATE INDEX IF NOT EXISTS idx_fmd_search_tsv
	ON %[1]s.fusion_memory_docs USING GIN (search_tsv)
	WHERE status = 'active' AND review_state IN ('', 'approved') AND level IN (1, 2);
`, schema)
}

func buildAuxSchemaDDL(schema string) string {
	return fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS %[1]s.fusion_memory_versions (
	id UUID PRIMARY KEY,
	doc_id UUID NOT NULL,
	revision BIGINT NOT NULL,
	event TEXT NOT NULL,
	old_markdown TEXT NOT NULL DEFAULT '',
	new_markdown TEXT NOT NULL DEFAULT '',
	snapshot JSONB NOT NULL DEFAULT '{}'::jsonb,
	actor_id TEXT NOT NULL DEFAULT '',
	actor_role TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_fmv_doc_rev
	ON %[1]s.fusion_memory_versions (doc_id, revision DESC);

CREATE TABLE IF NOT EXISTS %[1]s.fusion_memory_deliveries (
	delivery_key TEXT PRIMARY KEY,
	scope_digest TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	profile TEXT NOT NULL DEFAULT '',
	doc_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
	revision BIGINT NOT NULL DEFAULT 1,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS %[1]s.fusion_memory_recent_messages (
	session_scope TEXT NOT NULL,
	seq BIGSERIAL,
	role TEXT NOT NULL,
	content TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (session_scope, seq)
);

CREATE TABLE IF NOT EXISTS %[1]s.fusion_memory_access (
	doc_id UUID PRIMARY KEY REFERENCES %[1]s.fusion_memory_docs(id) ON DELETE CASCADE,
	recall_count BIGINT NOT NULL DEFAULT 0,
	last_recalled_at TIMESTAMPTZ
) WITH (fillfactor = 70);
`, schema)
}
