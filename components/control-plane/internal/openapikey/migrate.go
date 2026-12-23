package openapikey

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS platform_openapi_keys (
	id                 text PRIMARY KEY,
	workspace_id       text NOT NULL,
	name               text NOT NULL,
	description        text NOT NULL DEFAULT '',
	display_prefix     text NOT NULL,
	hash_scheme        text NOT NULL CHECK (hash_scheme IN ('fok_v1', 'legacy_fsk', 'legacy_ksk')),
	secret_hash        bytea NOT NULL UNIQUE,
	revision           bigint NOT NULL DEFAULT 1,
	created_by         text NOT NULL,
	created_at         timestamptz NOT NULL DEFAULT now(),
	expires_at         timestamptz NOT NULL,
	last_used_at       timestamptz,
	revoked_at         timestamptz,
	revoked_by         text NOT NULL DEFAULT '',
	legacy_source      text NOT NULL DEFAULT '',
	legacy_constraints jsonb
);

CREATE INDEX IF NOT EXISTS platform_openapi_keys_ws_active
	ON platform_openapi_keys (workspace_id, created_at DESC)
	WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS platform_openapi_key_grants (
	key_id        text NOT NULL REFERENCES platform_openapi_keys(id) ON DELETE CASCADE,
	scope         text NOT NULL,
	resource_type text NOT NULL CHECK (resource_type IN (
		'workspace', 'managed_agent', 'automation_flow', 'knowledge_sync_task', 'knowledge_base'
	)),
	resource_ids  text[] NOT NULL DEFAULT '{}',
	PRIMARY KEY (key_id, scope)
);

CREATE INDEX IF NOT EXISTS platform_openapi_key_grants_resource_gin
	ON platform_openapi_key_grants USING GIN (resource_ids);

CREATE TABLE IF NOT EXISTS platform_openapi_key_events (
	id           bigserial PRIMARY KEY,
	key_id       text NOT NULL REFERENCES platform_openapi_keys(id) ON DELETE CASCADE,
	workspace_id text NOT NULL,
	revision     bigint NOT NULL,
	action       text NOT NULL CHECK (action IN (
		'created', 'updated', 'renewed', 'rotated', 'owner_rebound', 'revoked'
	)),
	actor_id     text NOT NULL,
	summary      text NOT NULL DEFAULT '',
	created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS platform_openapi_key_events_key_created
	ON platform_openapi_key_events (key_id, created_at DESC);
`

const legacyMigrationSQL = `
DO $$
BEGIN
	IF to_regclass('public.agent_flow_tokens') IS NOT NULL THEN
		WITH ranked_flow_tokens AS (
			SELECT
				t.*,
				ROW_NUMBER() OVER (
					PARTITION BY t.secret_hash
					ORDER BY (t.revoked_at IS NULL) DESC, t.created_at DESC, t.id DESC
				) AS rn
			FROM agent_flow_tokens t
		)
		INSERT INTO platform_openapi_keys (
			id, workspace_id, name, description, display_prefix, hash_scheme,
			secret_hash, revision, created_by, created_at, expires_at,
			last_used_at, revoked_at, revoked_by, legacy_source, legacy_constraints
		)
		SELECT
			r.id,
			r.workspace_id,
			r.name,
			'从旧版 Automation Flow Token 自动迁移',
			'fsk_' || r.id || '_...',
			'legacy_fsk',
			r.secret_hash,
			1,
			r.created_by,
			r.created_at,
			r.expires_at,
			r.last_used_at,
			r.revoked_at,
			r.revoked_by,
			'agent_flow_token',
			NULL
		FROM ranked_flow_tokens r
		WHERE r.rn = 1
		ON CONFLICT DO NOTHING;

		INSERT INTO platform_openapi_key_grants (key_id, scope, resource_type, resource_ids)
		SELECT
			k.id,
			'automation:runs:create',
			CASE WHEN NULLIF(t.definition_id, '') IS NULL THEN 'workspace' ELSE 'automation_flow' END,
			CASE WHEN NULLIF(t.definition_id, '') IS NULL THEN ARRAY[]::text[] ELSE ARRAY[t.definition_id] END
		FROM agent_flow_tokens t
		JOIN platform_openapi_keys k ON k.id = t.id AND k.legacy_source = 'agent_flow_token'
		ON CONFLICT (key_id, scope) DO NOTHING;

		INSERT INTO platform_openapi_key_events (key_id, workspace_id, revision, action, actor_id, summary, created_at)
		SELECT
			k.id,
			k.workspace_id,
			1,
			'created',
			k.created_by,
			'从旧版 Automation Flow Token 无损迁入',
			k.created_at
		FROM platform_openapi_keys k
		WHERE k.legacy_source = 'agent_flow_token'
		  AND NOT EXISTS (
			  SELECT 1 FROM platform_openapi_key_events e WHERE e.key_id = k.id
		  );
	END IF;

	IF to_regclass('public.document_sync_import_tokens') IS NOT NULL THEN
		IF to_regclass('public.document_sync_roots') IS NOT NULL
		   AND EXISTS (
			   SELECT 1 FROM information_schema.columns
			   WHERE table_schema = 'public' AND table_name = 'document_sync_roots' AND column_name = 'task_config'
		   ) THEN
			INSERT INTO platform_openapi_keys (
				id, workspace_id, name, description, display_prefix, hash_scheme,
				secret_hash, revision, created_by, created_at, expires_at,
				last_used_at, revoked_at, revoked_by, legacy_source, legacy_constraints
			)
			SELECT
				it.id,
				it.workspace_id,
				LEFT(
					'知识同步导入 - ' || COALESCE(
						NULLIF(r.task_config->>'name', ''),
						NULLIF(r.task_config->>'apiSourceName', ''),
						it.task_id
					),
					100
				),
				'从旧版知识同步任务导入 Token 自动迁移',
				'ksk_••••••••',
				'legacy_ksk',
				it.secret_hash,
				1,
				it.created_by,
				it.created_at,
				it.expires_at,
				NULL,
				it.revoked_at,
				CASE WHEN it.revoked_at IS NOT NULL THEN it.created_by ELSE '' END,
				'knowledge_sync_import_token',
				jsonb_build_object('targetHash', it.target_hash)
			FROM document_sync_import_tokens it
			LEFT JOIN document_sync_roots r ON r.id = it.task_id
			ON CONFLICT DO NOTHING;
		ELSE
			INSERT INTO platform_openapi_keys (
				id, workspace_id, name, description, display_prefix, hash_scheme,
				secret_hash, revision, created_by, created_at, expires_at,
				last_used_at, revoked_at, revoked_by, legacy_source, legacy_constraints
			)
			SELECT
				it.id,
				it.workspace_id,
				LEFT('知识同步导入 - ' || it.task_id, 100),
				'从旧版知识同步任务导入 Token 自动迁移',
				'ksk_••••••••',
				'legacy_ksk',
				it.secret_hash,
				1,
				it.created_by,
				it.created_at,
				it.expires_at,
				NULL,
				it.revoked_at,
				CASE WHEN it.revoked_at IS NOT NULL THEN it.created_by ELSE '' END,
				'knowledge_sync_import_token',
				jsonb_build_object('targetHash', it.target_hash)
			FROM document_sync_import_tokens it
			ON CONFLICT DO NOTHING;
		END IF;

		INSERT INTO platform_openapi_key_grants (key_id, scope, resource_type, resource_ids)
		SELECT
			it.id,
			'knowledge:sync:import',
			'knowledge_sync_task',
			ARRAY[it.task_id]
		FROM document_sync_import_tokens it
		JOIN platform_openapi_keys k ON k.id = it.id AND k.legacy_source = 'knowledge_sync_import_token'
		ON CONFLICT (key_id, scope) DO NOTHING;

		INSERT INTO platform_openapi_key_events (key_id, workspace_id, revision, action, actor_id, summary, created_at)
		SELECT
			k.id,
			k.workspace_id,
			1,
			'created',
			k.created_by,
			'从旧版知识同步导入 Token 无损迁入',
			k.created_at
		FROM platform_openapi_keys k
		WHERE k.legacy_source = 'knowledge_sync_import_token'
		  AND NOT EXISTS (
			  SELECT 1 FROM platform_openapi_key_events e WHERE e.key_id = k.id
		  );
	END IF;
END $$;

ALTER TABLE platform_openapi_key_grants
	DROP CONSTRAINT IF EXISTS platform_openapi_key_grants_resource_type_check;
ALTER TABLE platform_openapi_key_grants
	ADD CONSTRAINT platform_openapi_key_grants_resource_type_check CHECK (
		resource_type IN ('workspace', 'managed_agent', 'automation_flow', 'knowledge_sync_task', 'knowledge_base')
	);
`

// Migrate 幂等创建 platform_openapi_keys 相关表与索引，并将存量 Flow/知识同步 Token 无损迁入统一表。
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, schemaSQL); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, legacyMigrationSQL); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
