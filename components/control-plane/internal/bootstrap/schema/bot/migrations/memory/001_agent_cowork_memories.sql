-- Agent Cowork 记忆 (P5): short, human-readable notes one assistant carries
-- into every Turn. Two scopes live in one table because they differ only in
-- visibility: 'shared' is the assistant's own memory across all of its chats,
-- 'group' is a note private to one external chat. Replay-safe: Migrate runs on
-- every boot.
CREATE TABLE IF NOT EXISTS agent_cowork_memories (
    id text PRIMARY KEY CHECK (id LIKE 'acm-%'),
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE RESTRICT,
    -- Deleting an assistant deletes its memory: the notes are meaningless
    -- without the identity that wrote them, and nothing else may inherit them.
    agent_cowork_id text NOT NULL REFERENCES agent_coworks(id) ON DELETE CASCADE,
    scope text NOT NULL CHECK (scope IN ('shared', 'group')),
    -- The group key is (provider, external_chat_id), not a chat binding row: a
    -- group note must survive re-binding the same chat, and must never leak
    -- into another chat that happens to reuse the binding.
    provider text NOT NULL DEFAULT '',
    external_chat_id text NOT NULL DEFAULT '',
    text text NOT NULL CHECK (text <> '' AND char_length(text) <= 1000),
    -- text_digest is the dedupe key: the same note written twice returns the
    -- first row instead of growing the injected block.
    text_digest text NOT NULL CHECK (text_digest <> ''),
    source_turn_id text NOT NULL DEFAULT '',
    source_conversation_id text NOT NULL DEFAULT '',
    created_via text NOT NULL CHECK (created_via IN ('tool', 'console')),
    revision bigint NOT NULL CHECK (revision > 0),
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    updated_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    deleted_by uuid NULL REFERENCES users(id) ON DELETE RESTRICT,
    deleted_at timestamptz NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    -- A group entry must name its chat; a shared entry must not carry one.
    CONSTRAINT agent_cowork_memories_scope_chat_check
        CHECK ((scope = 'group' AND provider <> '' AND external_chat_id <> '')
            OR (scope = 'shared' AND provider = '' AND external_chat_id = '')),
    CONSTRAINT agent_cowork_memories_deleted_check
        CHECK ((deleted_at IS NULL AND deleted_by IS NULL) OR (deleted_at IS NOT NULL AND deleted_by IS NOT NULL))
);
-- Dedupe applies to live rows only: forgetting a note and writing it again is
-- a legitimate sequence, and the tombstone must not block it.
CREATE UNIQUE INDEX IF NOT EXISTS agent_cowork_memories_digest_idx
    ON agent_cowork_memories(agent_cowork_id, scope, external_chat_id, text_digest)
    WHERE deleted_at IS NULL;
-- The per-Turn snapshot reads one assistant's live rows newest-first.
CREATE INDEX IF NOT EXISTS agent_cowork_memories_assistant_idx
    ON agent_cowork_memories(agent_cowork_id, scope, external_chat_id, created_at DESC, id)
    WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS agent_cowork_memories_workspace_idx
    ON agent_cowork_memories(workspace_id, agent_cowork_id, id);
