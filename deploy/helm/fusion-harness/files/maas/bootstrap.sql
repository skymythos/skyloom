\set ON_ERROR_STOP on
\getenv maas_user MAAS_POSTGRES_USER
\getenv maas_password MAAS_POSTGRES_PASSWORD
\getenv maas_database MAAS_POSTGRES_DATABASE
SELECT format('CREATE ROLE %I LOGIN NOINHERIT PASSWORD %L', :'maas_user', :'maas_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'maas_user') \gexec
SELECT format('ALTER ROLE %I LOGIN NOINHERIT PASSWORD %L', :'maas_user', :'maas_password') \gexec
SELECT format('CREATE DATABASE %I OWNER %I', :'maas_database', :'maas_user')
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = :'maas_database') \gexec
SELECT format('ALTER DATABASE %I OWNER TO %I', :'maas_database', :'maas_user') \gexec
SELECT format('GRANT ALL PRIVILEGES ON DATABASE %I TO %I', :'maas_database', :'maas_user') \gexec
\connect :maas_database
SELECT format('GRANT ALL PRIVILEGES ON SCHEMA public TO %I', :'maas_user') \gexec
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
