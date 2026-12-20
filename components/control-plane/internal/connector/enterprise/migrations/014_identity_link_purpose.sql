ALTER TABLE enterprise_connector.oauth_transactions
    ADD COLUMN IF NOT EXISTS browser_proof_hash bytea NULL;

ALTER TABLE enterprise_connector.oauth_transactions
    DROP CONSTRAINT IF EXISTS oauth_transactions_purpose_check;
ALTER TABLE enterprise_connector.oauth_transactions
    ADD CONSTRAINT oauth_transactions_purpose_check
    CHECK (purpose IN ('login','content_grant','identity_link'));

ALTER TABLE enterprise_connector.oauth_transactions
    DROP CONSTRAINT IF EXISTS oauth_transactions_check;
ALTER TABLE enterprise_connector.oauth_transactions
    ADD CONSTRAINT oauth_transactions_check
    CHECK (
        (purpose = 'login' AND owner_user_id IS NULL AND workspace_id IS NULL)
        OR (purpose = 'content_grant' AND owner_user_id IS NOT NULL AND workspace_id IS NOT NULL)
        OR (purpose = 'identity_link' AND owner_user_id IS NOT NULL AND workspace_id IS NULL AND browser_proof_hash IS NOT NULL AND octet_length(browser_proof_hash) = 32)
    );
