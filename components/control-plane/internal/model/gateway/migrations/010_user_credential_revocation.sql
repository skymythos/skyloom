ALTER TABLE user_llm_credential_revisions ADD COLUMN IF NOT EXISTS configured boolean NOT NULL DEFAULT true;
INSERT INTO user_llm_credential_revisions(user_id,gateway_id,revision,ciphertext,wrapped_dek,key_version,updated_at,configured)
SELECT user_id,gateway_id,revision,'','','',updated_at,false FROM user_llm_credentials WHERE NOT configured
ON CONFLICT DO NOTHING;
