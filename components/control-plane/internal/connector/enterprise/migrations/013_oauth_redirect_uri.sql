ALTER TABLE enterprise_connector.oauth_transactions ADD COLUMN IF NOT EXISTS redirect_uri text NOT NULL DEFAULT '';
