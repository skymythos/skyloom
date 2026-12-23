CREATE TABLE IF NOT EXISTS lark_bot_events (
  event_id text PRIMARY KEY,
  payload jsonb NOT NULL,
  payload_digest text NOT NULL,
  accepted_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE IF NOT EXISTS lark_bot_jobs (
  id text PRIMARY KEY,
  event_id text REFERENCES lark_bot_events(event_id),
  provider text NOT NULL,
  tenant_id text NOT NULL,
  chat_id text NOT NULL,
  sender_id text NOT NULL,
  event jsonb NOT NULL,
  snapshot jsonb,
  execution jsonb,
  reply_to text NOT NULL DEFAULT '',
  threaded boolean NOT NULL DEFAULT false,
  state text NOT NULL CHECK (state IN ('queued', 'leased', 'completed', 'failed')),
  attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  available_at timestamptz NOT NULL,
  accepted_sequence bigserial NOT NULL,
  lease_owner text NOT NULL DEFAULT '',
  lease_token text NOT NULL DEFAULT '',
  lease_until timestamptz,
  last_error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  completed_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS lark_bot_jobs_event_id_unique ON lark_bot_jobs(event_id) WHERE event_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS lark_bot_jobs_claim_idx ON lark_bot_jobs(state, available_at, accepted_sequence);
CREATE INDEX IF NOT EXISTS lark_bot_jobs_lane_idx ON lark_bot_jobs(provider, tenant_id, chat_id, sender_id, accepted_sequence);

CREATE TABLE IF NOT EXISTS lark_bot_sessions (
  provider text NOT NULL,
  tenant_id text NOT NULL,
  chat_id text NOT NULL,
  scope_id text NOT NULL,
  user_id text NOT NULL,
  revision bigint NOT NULL CHECK (revision > 0),
  body jsonb NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY(provider, tenant_id, chat_id, scope_id, user_id)
);

CREATE TABLE IF NOT EXISTS lark_bot_policies (
  provider text NOT NULL,
  tenant_id text NOT NULL,
  revision bigint NOT NULL CHECK (revision > 0),
  body jsonb NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY(provider, tenant_id)
);

CREATE TABLE IF NOT EXISTS lark_bot_replies (
  id text PRIMARY KEY,
  provider text NOT NULL,
  tenant_id text NOT NULL,
  event jsonb NOT NULL,
  session jsonb,
  text text NOT NULL,
  streaming boolean NOT NULL DEFAULT false,
  revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
  delivery jsonb NOT NULL DEFAULT '{}'::jsonb,
  external_message_id text NOT NULL DEFAULT '',
  reply_to text NOT NULL DEFAULT '',
  threaded boolean NOT NULL DEFAULT false,
  state text NOT NULL CHECK (state IN ('queued', 'leased', 'completed', 'failed')),
  attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  available_at timestamptz NOT NULL,
  lease_owner text NOT NULL DEFAULT '',
  lease_token text NOT NULL DEFAULT '',
  lease_until timestamptz,
  last_error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  completed_at timestamptz
);
ALTER TABLE lark_bot_replies ADD COLUMN IF NOT EXISTS streaming boolean NOT NULL DEFAULT false;
ALTER TABLE lark_bot_replies ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;
ALTER TABLE lark_bot_replies ADD COLUMN IF NOT EXISTS delivery jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE lark_bot_replies ADD COLUMN IF NOT EXISTS external_message_id text NOT NULL DEFAULT '';
ALTER TABLE lark_bot_replies DROP CONSTRAINT IF EXISTS lark_bot_replies_revision_check;
ALTER TABLE lark_bot_replies ADD CONSTRAINT lark_bot_replies_revision_check CHECK (revision > 0);
CREATE INDEX IF NOT EXISTS lark_bot_replies_claim_idx ON lark_bot_replies(provider, tenant_id, state, available_at);

CREATE TABLE IF NOT EXISTS lark_bot_routes (
  provider text NOT NULL,
  tenant_id text NOT NULL,
  chat_id text NOT NULL,
  root_id text NOT NULL,
  owner_id text NOT NULL DEFAULT '',
  policy_revision bigint NOT NULL CHECK (policy_revision >= 0),
  threaded boolean NOT NULL,
  primary_route boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY(provider, tenant_id, chat_id, root_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS lark_bot_routes_primary_unique
  ON lark_bot_routes(provider, tenant_id, chat_id, owner_id, policy_revision)
  WHERE primary_route;

ALTER TABLE lark_bot_replies ADD COLUMN IF NOT EXISTS view jsonb;

-- 未结束运行卡的刷新扫描只读取这部分行。
CREATE INDEX IF NOT EXISTS lark_bot_replies_agent_run_open_idx ON lark_bot_replies(provider, tenant_id, id)
  WHERE view ? 'agentRun' AND COALESCE(view->'agentRun'->>'terminal', 'false') <> 'true';

ALTER TABLE lark_bot_replies ADD COLUMN IF NOT EXISTS plain_text boolean NOT NULL DEFAULT false;

ALTER TABLE lark_bot_routes ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT '';
