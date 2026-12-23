\set ON_ERROR_STOP on
\getenv lightrag_password LIGHTRAG_POSTGRES_PASSWORD
SELECT format('CREATE ROLE lightrag LOGIN NOINHERIT PASSWORD %L', :'lightrag_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'lightrag') \gexec
ALTER ROLE lightrag LOGIN NOINHERIT PASSWORD :'lightrag_password';
CREATE EXTENSION IF NOT EXISTS vector;
CREATE SCHEMA IF NOT EXISTS lightrag AUTHORIZATION lightrag;
ALTER SCHEMA lightrag OWNER TO lightrag;
REVOKE ALL ON SCHEMA public FROM lightrag;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT CONNECT ON DATABASE fusion TO lightrag;
GRANT USAGE, CREATE ON SCHEMA lightrag TO lightrag;
ALTER ROLE lightrag IN DATABASE fusion SET search_path = lightrag, public;
