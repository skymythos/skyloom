package employee

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
)

const feedbackSelect = `SELECT feedback_id,employee_id,source_employee_id,author_user_id,workspace_id,content,work_record_id,created_at FROM fusion_employee_feedback `

// SaveFeedback 以作者和幂等键收敛重试；同键不同内容拒绝覆盖。
func (s *PostgresStore) SaveFeedback(ctx context.Context, author, key, fingerprint string, value Feedback) (Feedback, error) {
	if s == nil || s.pool == nil {
		return Feedback{}, ErrUnavailable
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO fusion_employee_feedback(feedback_id,employee_id,source_employee_id,author_user_id,workspace_id,content,work_record_id,idempotency_key,fingerprint,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(author_user_id,idempotency_key) DO NOTHING RETURNING created_at`, value.ID, value.EmployeeID, value.SourceEmployeeID, author, value.WorkspaceID, value.Content, value.WorkRecordID, key, fingerprint, value.CreatedAt).Scan(&value.CreatedAt)
	if err == nil {
		value.CreatedAt = value.CreatedAt.UTC()
		return value, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Feedback{}, err
	}
	existing, storedFingerprint, err := s.feedbackByKey(ctx, author, key)
	if err != nil {
		return Feedback{}, err
	}
	if storedFingerprint != fingerprint {
		return Feedback{}, ErrIdempotencyConflict
	}
	return existing, nil
}

func (s *PostgresStore) feedbackByKey(ctx context.Context, author, key string) (Feedback, string, error) {
	var value Feedback
	var fingerprint string
	row := s.pool.QueryRow(ctx, `SELECT feedback_id,employee_id,source_employee_id,author_user_id,workspace_id,content,work_record_id,created_at,fingerprint FROM fusion_employee_feedback WHERE author_user_id=$1 AND idempotency_key=$2`, author, key)
	err := row.Scan(&value.ID, &value.EmployeeID, &value.SourceEmployeeID, &value.AuthorUserID, &value.WorkspaceID, &value.Content, &value.WorkRecordID, &value.CreatedAt, &fingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return Feedback{}, "", ErrNotFound
	}
	value.CreatedAt = value.CreatedAt.UTC()
	return value, fingerprint, err
}

// ListFeedback 按员工及来源员工匹配；author 为空表示归属维护者读取全部反馈。
func (s *PostgresStore) ListFeedback(ctx context.Context, employeeID, author string, page, size int) ([]Feedback, int, error) {
	if s == nil || s.pool == nil {
		return nil, 0, ErrUnavailable
	}
	where := `WHERE (employee_id=$1 OR source_employee_id=$1)`
	args := []any{employeeID}
	if author != "" {
		where += ` AND author_user_id=$2`
		args = append(args, author)
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM fusion_employee_feedback `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := feedbackSelect + where + ` ORDER BY created_at DESC, feedback_id DESC LIMIT $` + strconv.Itoa(len(args)+1) + ` OFFSET $` + strconv.Itoa(len(args)+2)
	args = append(args, size, (page-1)*size)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Feedback{}
	for rows.Next() {
		var value Feedback
		if err = rows.Scan(&value.ID, &value.EmployeeID, &value.SourceEmployeeID, &value.AuthorUserID, &value.WorkspaceID, &value.Content, &value.WorkRecordID, &value.CreatedAt); err != nil {
			return nil, 0, err
		}
		value.CreatedAt = value.CreatedAt.UTC()
		items = append(items, value)
	}
	return items, total, rows.Err()
}

// FindSharedEmployee 用共享资产与版本把市场雇佣实例映射回归属创作员工。
func (s *PostgresStore) FindSharedEmployee(ctx context.Context, assetID, version string) (Instance, error) {
	if s == nil || s.pool == nil {
		return Instance{}, ErrUnavailable
	}
	if assetID == "" || version == "" {
		return Instance{}, ErrNotFound
	}
	return scanEmployee(s.pool.QueryRow(ctx, employeeSelect+`WHERE e.share_asset_id=$1 AND e.share_version=$2 ORDER BY e.updated_at DESC LIMIT 1`, assetID, version))
}
