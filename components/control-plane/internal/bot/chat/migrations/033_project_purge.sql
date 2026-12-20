-- 清理闸属于控制面，Runner失败或请求中断不能重新开放项目写入。
CREATE TABLE IF NOT EXISTS workspace_agent_project_purges (
 user_id text NOT NULL,
 workspace_id text NOT NULL,
 project_id text NOT NULL,
 request_sha256 text NOT NULL,
 state text NOT NULL CHECK(state IN ('purging','failed','completed')),
 failure_code text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(user_id,workspace_id,project_id)
);
-- 仅保留已清理会话ID，拒绝迟到请求重建来源索引；不保留对话正文。
ALTER TABLE workspace_agent_project_purges
 ADD COLUMN IF NOT EXISTS conversation_ids text[] NOT NULL DEFAULT '{}';
