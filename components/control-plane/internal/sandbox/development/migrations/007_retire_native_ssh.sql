-- 原生 SSH 功能整体退役；仅删除其专用存储，保留用户和开发环境记录。
DROP TABLE IF EXISTS ssh_access_targets;
DROP TABLE IF EXISTS user_development_ssh_public_keys;

ALTER TABLE user_personal_development_environments
    DROP COLUMN IF EXISTS ssh_public_key_id,
    DROP COLUMN IF EXISTS ssh_public_key_name,
    DROP COLUMN IF EXISTS ssh_public_key_sha256;

ALTER TABLE user_personal_development_environments
    ALTER COLUMN managed_services_json SET DEFAULT
    '[{"id":"workspace-api","displayName":"Workspace API","port":8081,"protocol":"http","exposure":"internal","healthProbe":"http","userVisible":true},{"id":"terminal","displayName":"Web Terminal","port":17681,"protocol":"websocket","exposure":"internal","healthProbe":"websocket","userVisible":true}]'::jsonb;

UPDATE user_personal_development_environments
SET managed_services_json = (
    SELECT COALESCE(jsonb_agg(service ORDER BY ordinal), '[]'::jsonb)
    FROM jsonb_array_elements(managed_services_json) WITH ORDINALITY AS services(service, ordinal)
    WHERE service->>'id' IS DISTINCT FROM 'ssh'
      AND service->>'protocol' IS DISTINCT FROM 'ssh'
)
WHERE jsonb_typeof(managed_services_json) = 'array'
  AND (managed_services_json @> '[{"id":"ssh"}]'::jsonb
       OR managed_services_json @> '[{"protocol":"ssh"}]'::jsonb);
