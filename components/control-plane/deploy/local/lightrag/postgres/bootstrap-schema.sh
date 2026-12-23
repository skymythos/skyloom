#!/usr/bin/env sh
set -eu

: "${LIGHTRAG_POSTGRES_PASSWORD:?LIGHTRAG_POSTGRES_PASSWORD is required}"
: "${POSTGRES_USER:?POSTGRES_USER is required}"
: "${POSTGRES_DB:?POSTGRES_DB is required}"

# Execute as the cluster administrator against the existing shared PostgreSQL
# instance.  The result is one constrained role and schema, never a LightRAG
# owned database or a second PostgreSQL service.
psql --set=ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
  --set=lightrag_password="$LIGHTRAG_POSTGRES_PASSWORD" \
  --set=lightrag_database="$POSTGRES_DB" <<'SQL'
SELECT format('CREATE ROLE %I LOGIN NOINHERIT PASSWORD %L', 'lightrag', :'lightrag_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'lightrag') \gexec
ALTER ROLE lightrag LOGIN NOINHERIT PASSWORD :'lightrag_password';

CREATE EXTENSION IF NOT EXISTS vector;
CREATE SCHEMA IF NOT EXISTS lightrag AUTHORIZATION lightrag;
ALTER SCHEMA lightrag OWNER TO lightrag;
REVOKE ALL ON SCHEMA public FROM lightrag;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT CONNECT ON DATABASE :"lightrag_database" TO lightrag;
GRANT USAGE, CREATE ON SCHEMA lightrag TO lightrag;
ALTER ROLE lightrag IN DATABASE :"lightrag_database" SET search_path = lightrag, public;
SQL
