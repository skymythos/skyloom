-- 不随环境 Purge 删除，也不因同一用户重新创建而复用操作版本。
CREATE SEQUENCE IF NOT EXISTS personal_environment_lifecycle_version AS bigint NO CYCLE;
