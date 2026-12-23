ALTER TABLE user_personal_development_environments
    ADD COLUMN IF NOT EXISTS managed_services_json jsonb NOT NULL DEFAULT
    '[{"id":"workspace-api","displayName":"Workspace API","port":8081,"protocol":"http","exposure":"internal","healthProbe":"http","userVisible":true},{"id":"terminal","displayName":"Web Terminal","port":17681,"protocol":"websocket","exposure":"internal","healthProbe":"websocket","userVisible":true}]'::jsonb;
