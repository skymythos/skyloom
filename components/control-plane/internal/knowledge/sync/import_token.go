package documentsync

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ImportToken 是任务导入凭据；秘密摘要和目标指纹不会序列化。
type ImportToken struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspaceId"`
	TaskID      string     `json:"taskId"`
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   time.Time  `json:"expiresAt"`
	RevokedAt   *time.Time `json:"revokedAt,omitempty"`
	SecretHash  []byte     `json:"-"`
	TargetHash  string     `json:"-"`
}

// ImportTokenRepository 管理每个任务的当前凭据；更新使用当前 ID 做比较交换。
type ImportTokenRepository interface {
	GetImportToken(context.Context, string) (ImportToken, error)
	FindImportToken(context.Context, []byte) (ImportToken, error)
	// SaveImportToken 比较当前 ID 并原子写入：空 expected 仅在无记录时插入；
	// 匹配当前 ID 则替换，过期 ID 返回 ErrRevision 且不改变当前记录。
	SaveImportToken(context.Context, ImportToken, string) error
}

const importColumns = `id,workspace_id,task_id,created_by,created_at,expires_at,revoked_at,secret_hash,target_hash`

func scanImportToken(row rowScanner) (ImportToken, error) {
	var v ImportToken
	err := row.Scan(&v.ID, &v.WorkspaceID, &v.TaskID, &v.CreatedBy, &v.CreatedAt, &v.ExpiresAt, &v.RevokedAt, &v.SecretHash, &v.TargetHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}
func (r *PostgresRepository) GetImportToken(ctx context.Context, task string) (ImportToken, error) {
	return scanImportToken(r.pool.QueryRow(ctx, `SELECT `+importColumns+` FROM document_sync_import_tokens WHERE task_id=$1`, task))
}
func (r *PostgresRepository) FindImportToken(ctx context.Context, hash []byte) (ImportToken, error) {
	return scanImportToken(r.pool.QueryRow(ctx, `SELECT `+importColumns+` FROM document_sync_import_tokens WHERE secret_hash=$1`, hash))
}
func (r *PostgresRepository) SaveImportToken(ctx context.Context, v ImportToken, expected string) error {
	var row pgx.Row
	if expected == "" {
		row = r.pool.QueryRow(ctx, `INSERT INTO document_sync_import_tokens (id,workspace_id,task_id,created_by,created_at,expires_at,revoked_at,secret_hash,target_hash) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING RETURNING id`, v.ID, v.WorkspaceID, v.TaskID, v.CreatedBy, v.CreatedAt, v.ExpiresAt, v.RevokedAt, v.SecretHash, v.TargetHash)
	} else {
		row = r.pool.QueryRow(ctx, `UPDATE document_sync_import_tokens SET id=$1,workspace_id=$2,created_by=$4,created_at=$5,expires_at=$6,revoked_at=$7,secret_hash=$8,target_hash=$9 WHERE task_id=$3 AND id=$10 RETURNING id`, v.ID, v.WorkspaceID, v.TaskID, v.CreatedBy, v.CreatedAt, v.ExpiresAt, v.RevokedAt, v.SecretHash, v.TargetHash, expected)
	}
	var id string
	if err := row.Scan(&id); errors.Is(err, pgx.ErrNoRows) {
		return ErrRevision
	} else {
		return err
	}
}
