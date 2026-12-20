package trackerconnector

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// 本文件是 PostgresRepository 的 Jira OAuth 持久化实现：部署级 OAuth app 配置、
// 一次性授权事务与每用户授权。加密与 AAD 由 registry 负责，仓库只做存储与 CAS。

const oauthConfigColumns = "connector_id,client_id,client_secret_ciphertext,wrapped_dek,key_version,revision,updated_at"

func scanOAuthConfig(row rowScanner) (oauthConfigRecord, error) {
	var value oauthConfigRecord
	err := row.Scan(&value.ConnectorID, &value.ClientID, &value.ClientSecretCiphertext, &value.WrappedDEK, &value.KeyVersion, &value.Revision, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return oauthConfigRecord{}, ErrNotFound
	}
	return value, err
}

// SaveOAuthConfig 以 expected revision 做 CAS：0 表示仅新建，>0 表示更新；
// 冲突（含并发新建）返回 ErrRevisionConflict。
func (r *PostgresRepository) SaveOAuthConfig(ctx context.Context, value oauthConfigRecord, expected uint64) (oauthConfigRecord, error) {
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, `INSERT INTO tracker_connector_oauth_configs(`+oauthConfigColumns+`) VALUES($1,$2,$3,$4,$5,1,$6) ON CONFLICT DO NOTHING RETURNING `+oauthConfigColumns,
			value.ConnectorID, value.ClientID, value.ClientSecretCiphertext, value.WrappedDEK, value.KeyVersion, value.UpdatedAt)
	} else {
		row = r.query.QueryRow(ctx, `UPDATE tracker_connector_oauth_configs SET client_id=$2,client_secret_ciphertext=$3,wrapped_dek=$4,key_version=$5,revision=revision+1,updated_at=$6 WHERE connector_id=$1 AND revision=$7 RETURNING `+oauthConfigColumns,
			value.ConnectorID, value.ClientID, value.ClientSecretCiphertext, value.WrappedDEK, value.KeyVersion, value.UpdatedAt, expected)
	}
	saved, err := scanOAuthConfig(row)
	if errors.Is(err, ErrNotFound) {
		return oauthConfigRecord{}, ErrRevisionConflict
	}
	return saved, err
}

// GetOAuthConfig 读取部署级 OAuth app 配置；不存在返回 ErrNotFound。
func (r *PostgresRepository) GetOAuthConfig(ctx context.Context, connectorID string) (oauthConfigRecord, error) {
	return scanOAuthConfig(r.query.QueryRow(ctx, `SELECT `+oauthConfigColumns+` FROM tracker_connector_oauth_configs WHERE connector_id=$1`, connectorID))
}

// SaveOAuthTransaction 清理已过期事务后写入新事务。state_hash 是主键，
// 理论上不会与并发流程冲突；冲突时按通用错误返回。
func (r *PostgresRepository) SaveOAuthTransaction(ctx context.Context, value oauthTransactionRecord) error {
	if _, err := r.query.Exec(ctx, `DELETE FROM tracker_oauth_transactions WHERE expires_at < $1`, value.CreatedAt); err != nil {
		return err
	}
	_, err := r.query.Exec(ctx, `INSERT INTO tracker_oauth_transactions(state_hash,connector_id,user_id,workspace_id,verifier_ciphertext,verifier_wrapped_dek,verifier_key_version,return_to,redirect_uri,expires_at,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		value.StateHash, value.ConnectorID, value.UserID, value.WorkspaceID, value.VerifierCiphertext, value.VerifierWrappedDEK, value.VerifierKeyVersion, value.ReturnTo, value.RedirectURI, value.ExpiresAt, value.CreatedAt)
	return err
}

const oauthTransactionColumns = "state_hash,connector_id,user_id,workspace_id,verifier_ciphertext,verifier_wrapped_dek,verifier_key_version,return_to,redirect_uri,expires_at,created_at"

func scanOAuthTransaction(row rowScanner) (oauthTransactionRecord, error) {
	var value oauthTransactionRecord
	err := row.Scan(&value.StateHash, &value.ConnectorID, &value.UserID, &value.WorkspaceID, &value.VerifierCiphertext, &value.VerifierWrappedDEK, &value.VerifierKeyVersion, &value.ReturnTo, &value.RedirectURI, &value.ExpiresAt, &value.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return oauthTransactionRecord{}, ErrNotFound
	}
	return value, err
}

// TakeOAuthTransaction 原子删除并返回事务，保证 state 只能被消费一次；
// 不存在（含已被消费）返回 ErrNotFound。
func (r *PostgresRepository) TakeOAuthTransaction(ctx context.Context, stateHash string) (oauthTransactionRecord, error) {
	return scanOAuthTransaction(r.query.QueryRow(ctx, `DELETE FROM tracker_oauth_transactions WHERE state_hash=$1 RETURNING `+oauthTransactionColumns, stateHash))
}

const oauthGrantColumns = "connector_id,user_id,workspace_id,ciphertext,wrapped_dek,key_version,cloud_id,account_id,scopes,expires_at,revision,updated_at"

func scanOAuthGrant(row rowScanner) (oauthGrantRecord, error) {
	var value oauthGrantRecord
	err := row.Scan(&value.ConnectorID, &value.UserID, &value.WorkspaceID, &value.Ciphertext, &value.WrappedDEK, &value.KeyVersion, &value.CloudID, &value.AccountID, &value.Scopes, &value.ExpiresAt, &value.Revision, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return oauthGrantRecord{}, ErrNotFound
	}
	return value, err
}

// ListOAuthGrants 返回用户全部授权（跨 connector 与 workspace），按主键排序。
func (r *PostgresRepository) ListOAuthGrants(ctx context.Context, userID string) ([]oauthGrantRecord, error) {
	rows, err := r.query.Query(ctx, `SELECT `+oauthGrantColumns+` FROM tracker_oauth_grants WHERE user_id=$1 ORDER BY connector_id,workspace_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []oauthGrantRecord{}
	for rows.Next() {
		value, scanErr := scanOAuthGrant(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// GetOAuthGrant 读取 (connector, user, workspace) 的授权；不存在返回 ErrNotFound。
func (r *PostgresRepository) GetOAuthGrant(ctx context.Context, connectorID, userID, workspaceID string) (oauthGrantRecord, error) {
	return scanOAuthGrant(r.query.QueryRow(ctx, `SELECT `+oauthGrantColumns+` FROM tracker_oauth_grants WHERE connector_id=$1 AND user_id=$2 AND workspace_id=$3`, connectorID, userID, workspaceID))
}

// SaveOAuthGrant 以 expected revision 做 CAS：0 表示首次授权（并发新建只有一个
// 成功），>0 表示轮换或重新授权；冲突返回 ErrRevisionConflict。
func (r *PostgresRepository) SaveOAuthGrant(ctx context.Context, value oauthGrantRecord, expected uint64) (oauthGrantRecord, error) {
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, `INSERT INTO tracker_oauth_grants(`+oauthGrantColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,1,$11) ON CONFLICT DO NOTHING RETURNING `+oauthGrantColumns,
			value.ConnectorID, value.UserID, value.WorkspaceID, value.Ciphertext, value.WrappedDEK, value.KeyVersion, value.CloudID, value.AccountID, value.Scopes, value.ExpiresAt, value.UpdatedAt)
	} else {
		row = r.query.QueryRow(ctx, `UPDATE tracker_oauth_grants SET ciphertext=$4,wrapped_dek=$5,key_version=$6,cloud_id=$7,account_id=$8,scopes=$9,expires_at=$10,revision=revision+1,updated_at=$11 WHERE connector_id=$1 AND user_id=$2 AND workspace_id=$3 AND revision=$12 RETURNING `+oauthGrantColumns,
			value.ConnectorID, value.UserID, value.WorkspaceID, value.Ciphertext, value.WrappedDEK, value.KeyVersion, value.CloudID, value.AccountID, value.Scopes, value.ExpiresAt, value.UpdatedAt, expected)
	}
	saved, err := scanOAuthGrant(row)
	if errors.Is(err, ErrNotFound) {
		return oauthGrantRecord{}, ErrRevisionConflict
	}
	return saved, err
}

// DeleteOAuthGrant 以 revision CAS 撤销授权。行被并发删除/轮换时分别返回
// ErrNotFound/ErrRevisionConflict，调用方可以重新读取状态。
func (r *PostgresRepository) DeleteOAuthGrant(ctx context.Context, connectorID, userID, workspaceID string, expected uint64) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var revision uint64
	if err = tx.QueryRow(ctx, `SELECT revision FROM tracker_oauth_grants WHERE connector_id=$1 AND user_id=$2 AND workspace_id=$3 FOR UPDATE`, connectorID, userID, workspaceID).Scan(&revision); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if revision != expected {
		return ErrRevisionConflict
	}
	if _, err = tx.Exec(ctx, `DELETE FROM tracker_oauth_grants WHERE connector_id=$1 AND user_id=$2 AND workspace_id=$3 AND revision=$4`, connectorID, userID, workspaceID, expected); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
