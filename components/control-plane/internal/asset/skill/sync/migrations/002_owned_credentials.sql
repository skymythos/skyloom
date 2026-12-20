ALTER TABLE skill_sync_sources ADD COLUMN IF NOT EXISTS credential_source text NOT NULL DEFAULT '';
ALTER TABLE skill_sync_sources ADD COLUMN IF NOT EXISTS credential_owner_user_id text NOT NULL DEFAULT '';

-- 保留源、历史和产物；未确定归属的旧授权不可继承平台 Token。
UPDATE skill_sync_sources SET paused=true,last_error='authorization_required',revision=revision+1
WHERE credential_source='' AND (NOT paused OR last_error<>'authorization_required');
