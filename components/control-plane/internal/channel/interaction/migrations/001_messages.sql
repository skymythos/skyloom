CREATE TABLE IF NOT EXISTS channel_interaction_messages (
 id text PRIMARY KEY, workspace_id text NOT NULL, item_id text NOT NULL, request_version text NOT NULL,
 revision bigint NOT NULL, target jsonb NOT NULL, external_message_id text NOT NULL DEFAULT '',
 view jsonb NOT NULL, delivery jsonb, lease_token text NOT NULL, confirmed boolean NOT NULL DEFAULT false
);
CREATE TABLE IF NOT EXISTS channel_interaction_actions (
 token_hash text PRIMARY KEY, message_id text NOT NULL REFERENCES channel_interaction_messages(id),
 item_id text NOT NULL, request_version text NOT NULL, action_id text NOT NULL, actor_user_id text NOT NULL,
 revision bigint NOT NULL, requires_reason boolean NOT NULL, operation_id text NOT NULL DEFAULT ''
);
