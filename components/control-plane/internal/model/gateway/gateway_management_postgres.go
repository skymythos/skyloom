package llmgateway

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) DeleteGateway(ctx context.Context, id string, expected uint64) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	gateway, err := scanGateway(tx.QueryRow(ctx, "SELECT id,kind,name,base_url,protocols,models,revision,source,enabled,catalog_type,source_gateway_id FROM llm_gateways WHERE id=$1 AND singleton IS TRUE AND deleted_at IS NULL FOR UPDATE", id))
	if err != nil {
		return err
	}
	if err = validateGatewayDeletion(gateway, expected); err != nil {
		return err
	}
	used, err := gatewayReferencesExist(ctx, tx, id)
	if err != nil {
		return err
	}
	if used {
		return ErrGatewayInUse
	}
	if err = revokePostgresGatewayCredentials(ctx, tx, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE llm_gateways SET deleted_at=now(),enabled=false,revision=revision+1,updated_at=now() WHERE id=$1 AND revision=$2", id, expected); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func gatewayReferencesExist(ctx context.Context, tx pgx.Tx, id string) (bool, error) {
	var used bool
	err := tx.QueryRow(ctx, `SELECT
		EXISTS(SELECT 1 FROM platform_agent_model_selection WHERE gateway_id=$1) OR
		EXISTS(SELECT 1 FROM platform_developer_agent_cli_profiles WHERE gateway_id=$1 AND enabled)`, id).Scan(&used)
	if err != nil || used {
		return used, err
	}
	var knowledgeInstalled bool
	if err = tx.QueryRow(ctx, "SELECT to_regclass('knowledge_control.platform_models') IS NOT NULL").Scan(&knowledgeInstalled); err != nil || !knowledgeInstalled {
		return false, err
	}
	err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM knowledge_control.platform_models WHERE gateway_id=$1)", id).Scan(&used)
	return used, err
}

func revokePostgresGatewayCredentials(ctx context.Context, tx pgx.Tx, id string) error {
	for _, statement := range []string{
		`WITH revoked AS (
		 UPDATE user_llm_credentials SET ciphertext=NULL,wrapped_dek=NULL,key_version=NULL,configured=false,revision=revision+1,updated_at=now() WHERE gateway_id=$1 AND configured
		 RETURNING user_id,gateway_id,revision,updated_at)
		 INSERT INTO user_llm_credential_revisions(user_id,gateway_id,revision,configured,updated_at,ciphertext,wrapped_dek,key_version) SELECT user_id,gateway_id,revision,false,updated_at,'','','' FROM revoked`,
		`WITH revoked AS (
		 UPDATE platform_llm_credentials SET configured=false,revision=revision+1,updated_at=now() WHERE gateway_id=$1 AND configured
		 RETURNING gateway_id,revision,updated_at)
		 INSERT INTO platform_llm_credential_revisions(gateway_id,revision,configured,updated_at) SELECT gateway_id,revision,false,updated_at FROM revoked`,
		`WITH revoked AS (
		 UPDATE workspace_llm_credentials SET configured=false,revision=revision+1,updated_at=now() WHERE gateway_id=$1 AND configured
		 RETURNING workspace_id,gateway_id,revision,updated_at)
		 INSERT INTO workspace_llm_credential_revisions(workspace_id,gateway_id,revision,configured,updated_at) SELECT workspace_id,gateway_id,revision,false,updated_at FROM revoked`,
	} {
		if _, err := tx.Exec(ctx, statement, id); err != nil {
			return err
		}
	}
	return nil
}
