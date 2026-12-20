INSERT INTO environment_config_environments (id,name,description,revision,created_by,updated_by,created_at,updated_at)
VALUES ('default','默认','个人开发机预装资产的默认配置',1,'system','system',now(),now())
ON CONFLICT (id) DO NOTHING;
