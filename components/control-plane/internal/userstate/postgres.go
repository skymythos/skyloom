package userstate

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}
func scanResource(row pgx.Row) (ResourceState, error) {
	var value ResourceState
	err := row.Scan(&value.UserID, &value.WorkspaceID, &value.Kind, &value.ResourceID, &value.Favorite, &value.Installed, &value.LastOpenedAt, &value.Revision, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResourceState{}, ErrNotFound
	}
	return value, err
}

func scanNotification(row pgx.Row) (Notification, error) {
	var value Notification
	var targetKind, targetID, targetWorkspaceID *string
	err := row.Scan(&value.ID, &value.UserID, &value.WorkspaceID, &value.SourceKey, &targetKind, &targetID, &targetWorkspaceID, &value.Kind, &value.Title, &value.Detail, &value.Link, &value.ReadAt, &value.CreatedAt)
	if err == nil && targetKind != nil {
		value.Target = &NotificationTarget{Kind: *targetKind, ID: *targetID, WorkspaceID: *targetWorkspaceID}
	}
	return value, err
}
func (r *PostgresRepository) ListResourceStates(ctx context.Context, userID, workspaceID, kind string) ([]ResourceState, error) {
	rows, err := r.pool.Query(ctx, `SELECT user_id::text, workspace_id, kind, resource_id, favorite, installed, last_opened_at, revision, updated_at FROM workspace_resource_states WHERE user_id=$1 AND workspace_id=$2 AND kind=$3 ORDER BY last_opened_at DESC NULLS LAST, updated_at DESC`, userID, workspaceID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []ResourceState{}
	for rows.Next() {
		value, scanErr := scanResource(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) GetResourceState(ctx context.Context, userID, workspaceID, kind, resourceID string) (ResourceState, error) {
	return scanResource(r.pool.QueryRow(ctx, `SELECT user_id::text, workspace_id, kind, resource_id, favorite, installed, last_opened_at, revision, updated_at FROM workspace_resource_states WHERE user_id=$1 AND workspace_id=$2 AND kind=$3 AND resource_id=$4`, userID, workspaceID, kind, resourceID))
}

func (r *PostgresRepository) SaveResourceState(ctx context.Context, value ResourceState, expected uint64) (ResourceState, error) {
	if expected == 0 {
		value.Revision = 1
		_, err := r.pool.Exec(ctx, `INSERT INTO workspace_resource_states(user_id,workspace_id,kind,resource_id,favorite,installed,last_opened_at,revision,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,1,$8)`, value.UserID, value.WorkspaceID, value.Kind, value.ResourceID, value.Favorite, value.Installed, value.LastOpenedAt, value.UpdatedAt)
		if err != nil {
			return ResourceState{}, ErrConflict
		}
		return value, nil
	}
	updated, err := scanResource(r.pool.QueryRow(ctx, `UPDATE workspace_resource_states SET favorite=$5,installed=$6,last_opened_at=$7,revision=revision+1,updated_at=$8 WHERE user_id=$1 AND workspace_id=$2 AND kind=$3 AND resource_id=$4 AND revision=$9 RETURNING user_id::text,workspace_id,kind,resource_id,favorite,installed,last_opened_at,revision,updated_at`, value.UserID, value.WorkspaceID, value.Kind, value.ResourceID, value.Favorite, value.Installed, value.LastOpenedAt, value.UpdatedAt, expected))
	if errors.Is(err, ErrNotFound) {
		return ResourceState{}, ErrConflict
	}
	return updated, err
}

func (r *PostgresRepository) ListNotifications(ctx context.Context, userID, workspaceID string) ([]Notification, error) {
	rows, err := r.pool.Query(ctx, `SELECT id,user_id::text,workspace_id,COALESCE(source_key,''),target_kind,target_id,target_workspace_id,kind,title,detail,link,read_at,created_at FROM workspace_notifications WHERE user_id=$1 AND workspace_id=$2 ORDER BY created_at DESC LIMIT 100`, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Notification{}
	for rows.Next() {
		value, scanErr := scanNotification(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) SaveNotification(ctx context.Context, value Notification) error {
	_, err := r.UpsertNotification(ctx, value)
	return err
}

// UpsertNotification 将同一用户、工作区和非空来源键的重投写入原记录，返回其稳定 ID、创建与已读时间。
// 例如相同 sourceKey 的第二次内容更新返回首次 ID；无 sourceKey 的两次调用各插入新记录。
func (r *PostgresRepository) UpsertNotification(ctx context.Context, value Notification) (Notification, error) {
	var targetKind, targetID, targetWorkspaceID any
	if value.Target != nil {
		targetKind, targetID, targetWorkspaceID = value.Target.Kind, value.Target.ID, value.Target.WorkspaceID
	}
	return scanNotification(r.pool.QueryRow(ctx, `
		INSERT INTO workspace_notifications(id,user_id,workspace_id,source_key,target_kind,target_id,target_workspace_id,kind,title,detail,link,read_at,created_at)
		VALUES($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT (user_id,workspace_id,source_key) WHERE source_key IS NOT NULL
		DO UPDATE SET kind=EXCLUDED.kind,title=EXCLUDED.title,detail=EXCLUDED.detail,link=EXCLUDED.link,
			target_kind=EXCLUDED.target_kind,target_id=EXCLUDED.target_id,target_workspace_id=EXCLUDED.target_workspace_id
		RETURNING id,user_id::text,workspace_id,COALESCE(source_key,''),target_kind,target_id,target_workspace_id,kind,title,detail,link,read_at,created_at`,
		value.ID, value.UserID, value.WorkspaceID, value.SourceKey, targetKind, targetID, targetWorkspaceID,
		value.Kind, value.Title, value.Detail, value.Link, value.ReadAt, value.CreatedAt))
}

func (r *PostgresRepository) MarkNotificationsRead(ctx context.Context, userID, workspaceID string, ids []string, at time.Time) error {
	_, err := r.pool.Exec(ctx, `UPDATE workspace_notifications SET read_at=$4 WHERE user_id=$1 AND workspace_id=$2 AND read_at IS NULL AND (cardinality($3::text[])=0 OR id=ANY($3::text[]))`, userID, workspaceID, ids, at)
	return err
}

var _ Repository = (*PostgresRepository)(nil)
