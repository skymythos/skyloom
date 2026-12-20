CREATE TABLE IF NOT EXISTS oidc_login_transactions (
  id uuid PRIMARY KEY,
  state_hash bytea NOT NULL UNIQUE,
  browser_hash bytea NOT NULL,
  status text NOT NULL CHECK (status IN ('pending','exchanging','completed','failed')),
  expires_at timestamptz NOT NULL,
  payload jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS oidc_login_transaction_expiry ON oidc_login_transactions(expires_at);

CREATE TABLE IF NOT EXISTS oidc_login_bindings (
  id uuid PRIMARY KEY,
  connection_id text NOT NULL,
  issuer text NOT NULL,
  subject text NOT NULL,
  user_id uuid NOT NULL REFERENCES users(id),
  status text NOT NULL CHECK (status IN ('active','revoked')),
  linked_at timestamptz NOT NULL,
  last_login_at timestamptz,
  revoked_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS oidc_login_binding_subject
  ON oidc_login_bindings(connection_id,issuer,subject) WHERE status='active';
CREATE UNIQUE INDEX IF NOT EXISTS oidc_login_binding_user
  ON oidc_login_bindings(connection_id,user_id) WHERE status='active';
