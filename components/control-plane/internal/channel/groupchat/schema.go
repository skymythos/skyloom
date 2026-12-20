package groupchat

const schema = `
CREATE TABLE IF NOT EXISTS fusion_group_chats (
 id text PRIMARY KEY, topic_id text NOT NULL UNIQUE, name text NOT NULL, owner_id text NOT NULL,
 audience_revision bigint NOT NULL DEFAULT 1,
 create_key text NOT NULL, create_digest text NOT NULL, UNIQUE(owner_id,create_key)
);
CREATE TABLE IF NOT EXISTS fusion_group_topics (
 id text PRIMARY KEY,group_id text NOT NULL REFERENCES fusion_group_chats(id),external_thread_id text NOT NULL,
 generation text NOT NULL,committed_seq bigint NOT NULL DEFAULT 0,UNIQUE(group_id,external_thread_id)
);
CREATE TABLE IF NOT EXISTS fusion_group_members (
 group_id text NOT NULL REFERENCES fusion_group_chats(id), user_id text NOT NULL, workspace_id text NOT NULL,
 can_read boolean NOT NULL, can_write boolean NOT NULL, history_from bigint NOT NULL DEFAULT 1,
 PRIMARY KEY(group_id,user_id)
);
CREATE TABLE IF NOT EXISTS fusion_group_collection_topics (
 topic_id text PRIMARY KEY REFERENCES fusion_group_topics(id), history_from bigint NOT NULL
);
CREATE TABLE IF NOT EXISTS fusion_group_member_history (
 topic_id text NOT NULL REFERENCES fusion_group_topics(id), user_id text NOT NULL,history_from bigint NOT NULL,
 PRIMARY KEY(topic_id,user_id)
);
CREATE TABLE IF NOT EXISTS fusion_group_channels (
 group_id text NOT NULL REFERENCES fusion_group_chats(id), provider text NOT NULL, installation_id text NOT NULL, external_group_id text NOT NULL,
 UNIQUE(provider,installation_id,external_group_id)
);
ALTER TABLE fusion_group_chats ADD COLUMN IF NOT EXISTS bound_workspace_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_chats ADD COLUMN IF NOT EXISTS shared_sandbox_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE fusion_group_channels ADD COLUMN IF NOT EXISTS namespace_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_channels ADD COLUMN IF NOT EXISTS channel_kind text NOT NULL DEFAULT 'platform_bot';
ALTER TABLE fusion_group_channels ADD COLUMN IF NOT EXISTS connection_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_channels ADD COLUMN IF NOT EXISTS agent_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_channels ADD COLUMN IF NOT EXISTS is_primary_collector boolean NOT NULL DEFAULT false;
ALTER TABLE fusion_group_channels ADD COLUMN IF NOT EXISTS group_all_msg_verified boolean NOT NULL DEFAULT false;
ALTER TABLE fusion_group_channels ADD COLUMN IF NOT EXISTS explicit_link boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX IF NOT EXISTS fusion_group_channels_primary_collector_uniq ON fusion_group_channels(group_id) WHERE is_primary_collector = true;
ALTER TABLE fusion_group_channels DROP CONSTRAINT IF EXISTS fusion_group_channels_pkey;
CREATE TABLE IF NOT EXISTS fusion_group_channel_identities (
 namespace_id text NOT NULL,provider text NOT NULL,external_group_id text NOT NULL,
 group_id text NOT NULL REFERENCES fusion_group_chats(id),PRIMARY KEY(namespace_id,provider,external_group_id)
);
CREATE TABLE IF NOT EXISTS fusion_group_events (
 group_id text NOT NULL REFERENCES fusion_group_chats(id),topic_id text NOT NULL REFERENCES fusion_group_topics(id), seq bigint NOT NULL, message_id text NOT NULL, revision bigint NOT NULL,
 sender_id text NOT NULL, actor_id text NOT NULL,target_actor_id text NOT NULL, reply_to text NOT NULL, source text NOT NULL, deleted boolean NOT NULL,
 body_key text NOT NULL, digest text NOT NULL, request_key text NOT NULL, request_digest text NOT NULL, delivery_state text NOT NULL,
 PRIMARY KEY(topic_id,seq),UNIQUE(topic_id,message_id,revision),UNIQUE(group_id,request_key)
);
CREATE TABLE IF NOT EXISTS fusion_group_outbox (
 group_id text NOT NULL,topic_id text NOT NULL, seq bigint NOT NULL, state text NOT NULL DEFAULT 'pending', provider_message_id text NOT NULL DEFAULT '',
	last_attempt_at timestamptz, claim_token text NOT NULL DEFAULT '', checkpoint_key text NOT NULL DEFAULT '', checkpoint_digest text NOT NULL DEFAULT '',
 PRIMARY KEY(topic_id,seq), FOREIGN KEY(topic_id,seq) REFERENCES fusion_group_events(topic_id,seq)
);
ALTER TABLE fusion_group_events ADD COLUMN IF NOT EXISTS external_message_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_events ADD COLUMN IF NOT EXISTS author_kind text NOT NULL DEFAULT 'human';
ALTER TABLE fusion_group_events ADD COLUMN IF NOT EXISTS author_agent_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_events ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();
CREATE UNIQUE INDEX IF NOT EXISTS fusion_group_events_external_message ON fusion_group_events(group_id,external_message_id) WHERE external_message_id<>'' AND source='im';
ALTER TABLE fusion_group_outbox ADD COLUMN IF NOT EXISTS delivery_receipt_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_outbox ADD COLUMN IF NOT EXISTS last_attempt_at timestamptz;
ALTER TABLE fusion_group_outbox ADD COLUMN IF NOT EXISTS external_thread_id text;
UPDATE fusion_group_outbox o SET external_thread_id=t.external_thread_id FROM fusion_group_topics t WHERE t.id=o.topic_id AND o.external_thread_id IS NULL;
ALTER TABLE fusion_group_outbox ALTER COLUMN external_thread_id SET DEFAULT '';
ALTER TABLE fusion_group_outbox ALTER COLUMN external_thread_id SET NOT NULL;
ALTER TABLE fusion_group_outbox ADD COLUMN IF NOT EXISTS provider text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_outbox ADD COLUMN IF NOT EXISTS installation_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_outbox ADD COLUMN IF NOT EXISTS external_group_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_group_outbox ADD COLUMN IF NOT EXISTS publication jsonb;
ALTER TABLE fusion_group_outbox ADD COLUMN IF NOT EXISTS progress_execution_id text NOT NULL DEFAULT '';
UPDATE fusion_group_outbox o SET provider=c.provider,installation_id=c.installation_id,external_group_id=c.external_group_id
 FROM fusion_group_channels c WHERE o.group_id=c.group_id AND o.provider=''
 AND (SELECT count(*) FROM fusion_group_channels routes WHERE routes.group_id=o.group_id)=1;
CREATE TABLE IF NOT EXISTS fusion_group_invocations (
 id text PRIMARY KEY,group_id text NOT NULL,topic_id text NOT NULL,message_id text NOT NULL,seq bigint NOT NULL,
 owner_id text NOT NULL,workspace_id text NOT NULL,employee_id text NOT NULL,
 provider text NOT NULL,installation_id text NOT NULL,source jsonb NOT NULL,snapshot_id text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'pending',attempts integer NOT NULL DEFAULT 0,available_at timestamptz NOT NULL DEFAULT now(),
 claim_token text NOT NULL DEFAULT '',lease_until timestamptz,failure_code text NOT NULL DEFAULT '',
 FOREIGN KEY(topic_id,seq) REFERENCES fusion_group_events(topic_id,seq)
);
CREATE INDEX IF NOT EXISTS fusion_group_invocations_pending ON fusion_group_invocations(provider,installation_id,available_at) WHERE state IN ('pending','running');
CREATE TABLE IF NOT EXISTS fusion_group_snapshots (
 id text PRIMARY KEY,group_id text NOT NULL REFERENCES fusion_group_chats(id),audience_revision bigint NOT NULL,history_from bigint NOT NULL,
 cutoff_seq bigint NOT NULL,object_key text NOT NULL,digest text NOT NULL
);
CREATE TABLE IF NOT EXISTS fusion_group_consumers (
 group_id text NOT NULL REFERENCES fusion_group_chats(id),topic_id text NOT NULL REFERENCES fusion_group_topics(id),owner_id text NOT NULL,consumer_id text NOT NULL,runtime_generation text NOT NULL,
 audience_revision bigint NOT NULL,snapshot_id text NOT NULL,applied_seq bigint NOT NULL DEFAULT -1,ack_digest text NOT NULL DEFAULT '',
 PRIMARY KEY(topic_id,owner_id,consumer_id)
);
CREATE TABLE IF NOT EXISTS fusion_group_admissions (
 owner_id text NOT NULL,turn_id text NOT NULL,group_id text NOT NULL,snapshot_id text NOT NULL,PRIMARY KEY(owner_id,turn_id)
);`
