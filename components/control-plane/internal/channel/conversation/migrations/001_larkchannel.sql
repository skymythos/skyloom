CREATE TABLE IF NOT EXISTS lark_channel_event_receipts (
  provider text NOT NULL, tenant_id text NOT NULL, event_id text NOT NULL, payload_sha256 text NOT NULL, state text NOT NULL,
  failure_code text NOT NULL DEFAULT '', received_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
  , PRIMARY KEY(provider, tenant_id, event_id)
);
CREATE TABLE IF NOT EXISTS lark_channel_thread_bindings (
  provider text NOT NULL, tenant_id text NOT NULL, external_chat_id text NOT NULL, external_thread_id text NOT NULL, user_id text NOT NULL, workspace_id text NOT NULL,
  agent_bot_id text NOT NULL, conversation_id text NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
  , PRIMARY KEY(provider, tenant_id, external_chat_id, external_thread_id)
);
CREATE TABLE IF NOT EXISTS lark_channel_chat_bindings (
  provider text NOT NULL, tenant_id text NOT NULL, external_chat_id text NOT NULL, user_id text NOT NULL, workspace_id text NOT NULL,
  agent_bot_id text NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
  PRIMARY KEY(provider, tenant_id, external_chat_id)
);
CREATE TABLE IF NOT EXISTS lark_channel_message_bindings (
  provider text NOT NULL, tenant_id text NOT NULL, external_message_id text NOT NULL, event_id text NOT NULL, external_chat_id text NOT NULL, external_thread_id text NOT NULL,
  user_id text NOT NULL, workspace_id text NOT NULL, agent_bot_id text NOT NULL, conversation_id text NOT NULL,
  submit_key text NOT NULL UNIQUE, turn_id text NOT NULL DEFAULT '', state text NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
  PRIMARY KEY(provider, tenant_id, external_message_id)
);
ALTER TABLE lark_channel_message_bindings ADD COLUMN IF NOT EXISTS external_chat_id text NOT NULL DEFAULT '';
ALTER TABLE lark_channel_message_bindings ADD COLUMN IF NOT EXISTS sender_external_id text NOT NULL DEFAULT '';
-- ListReplyCandidates only visits rows still awaiting a reply; the partial
-- index keeps that scan off the historical (delivered) rows.
CREATE INDEX IF NOT EXISTS lark_channel_message_bindings_state_idx ON lark_channel_message_bindings(state) WHERE state = 'submitted';
-- A group chat binding is a flow result destination. Existing rows are direct
-- bindings and keep working unchanged.
ALTER TABLE lark_channel_chat_bindings ADD COLUMN IF NOT EXISTS chat_type text NOT NULL DEFAULT 'direct';
ALTER TABLE lark_channel_chat_bindings ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true;
ALTER TABLE lark_channel_chat_bindings ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;
ALTER TABLE lark_channel_chat_bindings ADD COLUMN IF NOT EXISTS updated_by text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS lark_channel_chat_bindings_workspace_idx ON lark_channel_chat_bindings(workspace_id, created_at);
CREATE TABLE IF NOT EXISTS lark_channel_outbox (
  id text PRIMARY KEY, dedupe_key text NOT NULL UNIQUE, kind text NOT NULL, payload bytea NOT NULL,
  state text NOT NULL, attempts integer NOT NULL CHECK(attempts >= 0), available_at timestamptz NOT NULL,
  lease_owner text NOT NULL DEFAULT '', lease_token text NOT NULL DEFAULT '', lease_until timestamptz NULL,
  last_error text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
  delivered_at timestamptz NULL, dead_lettered_at timestamptz NULL
);
CREATE INDEX IF NOT EXISTS lark_channel_outbox_claim_idx ON lark_channel_outbox(state, available_at) WHERE state IN ('queued', 'leased');
-- One in-place progress card per Turn (design §6 `progress`). The row is the
-- dedupe and throttle authority: digest is the card content identity without
-- elapsed time, enqueued_at is when the card was last queued for delivery and
-- terminal marks the final patch, after which the Turn is no longer polled.
-- card_message_id is the Lark message the delivery worker patches in place.
CREATE TABLE IF NOT EXISTS lark_channel_progress_cards (
  provider text NOT NULL, tenant_id text NOT NULL, turn_id text NOT NULL,
  external_chat_id text NOT NULL, external_thread_id text NOT NULL, conversation_id text NOT NULL,
  card_message_id text NOT NULL DEFAULT '', digest text NOT NULL DEFAULT '',
  sequence bigint NOT NULL DEFAULT 0, terminal boolean NOT NULL DEFAULT false,
  enqueued_at timestamptz NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
  PRIMARY KEY(provider, tenant_id, turn_id)
);

-- 卡片操作先持久接收，再重新鉴权并执行；唯一 id 收敛重复回调和冲突答案。
CREATE TABLE IF NOT EXISTS lark_channel_card_actions (
  id text PRIMARY KEY, provider text NOT NULL, tenant_id text NOT NULL, payload bytea NOT NULL, digest text NOT NULL,
  state text NOT NULL, actor_user_id text NOT NULL, attempts integer NOT NULL DEFAULT 0,
  available_at timestamptz NOT NULL, lease_token text NOT NULL DEFAULT '', lease_until timestamptz,
  created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS lark_channel_card_actions_pending_idx ON lark_channel_card_actions(available_at) WHERE state IN ('queued','running');
