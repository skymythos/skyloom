package gitconnector

import (
	"context"
	_ "embed"
	"errors"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/002_workspace_git_credentials.sql
var workspaceCredentialMigration string

func scanWorkspaceCredential(row rowScanner) (encryptedWorkspaceCredential, error) {
	var value encryptedWorkspaceCredential
	err := row.Scan(&value.WorkspaceID, &value.ConnectorID, &value.Revision, &value.Ciphertext, &value.WrappedDEK, &value.KeyVersion, &value.Configured, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return encryptedWorkspaceCredential{}, ErrNotFound
	}
	return value, err
}

const workspaceGitFields = "r.workspace_id,r.connector_id,r.revision,r.ciphertext,r.wrapped_dek,r.key_version,r.configured,r.updated_at"

func (r *PostgresRepository) GetWorkspaceCredential(ctx context.Context, workspaceID, connectorID string, revision uint64) (encryptedWorkspaceCredential, error) {
	if revision == 0 {
		return scanWorkspaceCredential(r.query.QueryRow(ctx, "SELECT "+workspaceGitFields+" FROM workspace_git_credentials h JOIN workspace_git_credential_revisions r USING (workspace_id,connector_id,revision) WHERE h.workspace_id=$1 AND h.connector_id=$2", workspaceID, connectorID))
	}
	return scanWorkspaceCredential(r.query.QueryRow(ctx, "SELECT "+workspaceGitFields+" FROM workspace_git_credentials h JOIN workspace_git_credential_revisions r USING (workspace_id,connector_id) WHERE h.workspace_id=$1 AND h.connector_id=$2 AND r.revision=$3 AND h.configured AND NOT EXISTS (SELECT 1 FROM workspace_git_credential_revisions revoked WHERE revoked.workspace_id=$1 AND revoked.connector_id=$2 AND revoked.revision>$3 AND NOT revoked.configured)", workspaceID, connectorID, revision))
}

// SaveWorkspaceCredential 原子地提交 CAS 头与不可变版本；失败时不留下孤立版本。
func (r *PostgresRepository) SaveWorkspaceCredential(ctx context.Context, value encryptedWorkspaceCredential, expected uint64) (encryptedWorkspaceCredential, error) {
	query := `WITH head AS (
INSERT INTO workspace_git_credentials(workspace_id,connector_id,revision,configured,updated_at) SELECT $1,$2,$3,$7,$8 WHERE $9::bigint=0 OR EXISTS (SELECT 1 FROM workspace_git_credentials existing WHERE existing.workspace_id=$1 AND existing.connector_id=$2)
ON CONFLICT (workspace_id,connector_id) DO UPDATE SET revision=excluded.revision,configured=excluded.configured,updated_at=excluded.updated_at
WHERE workspace_git_credentials.revision=$9 RETURNING workspace_id,connector_id)
INSERT INTO workspace_git_credential_revisions AS r(workspace_id,connector_id,revision,ciphertext,wrapped_dek,key_version,configured,updated_at)
SELECT head.workspace_id,head.connector_id,$3,$4,$5,$6,$7,$8 FROM head RETURNING ` + workspaceGitFields
	saved, err := scanWorkspaceCredential(r.query.QueryRow(ctx, query, value.WorkspaceID, value.ConnectorID, expected+1, value.Ciphertext, value.WrappedDEK, value.KeyVersion, value.Configured, value.UpdatedAt, expected))
	if errors.Is(err, ErrNotFound) {
		return encryptedWorkspaceCredential{}, ErrRevisionConflict
	}
	return saved, err
}
