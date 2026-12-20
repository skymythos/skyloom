package planningstore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRepository 将规划请求、生成快照、定稿回执和 outbox 作为一个持久化权威。
type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}
func (r *PostgresRepository) SaveGenerated(ctx context.Context, snapshot flowplanner.Snapshot) (GeneratedSnapshot, error) {
	if r == nil || r.pool == nil || !validGenerated(snapshot) {
		return GeneratedSnapshot{}, ErrInvalid
	}
	payload, err := json.Marshal(cloneSnapshot(snapshot))
	if err != nil {
		return GeneratedSnapshot{}, err
	}
	tag, err := r.pool.Exec(ctx, `INSERT INTO workflow_generated_flow_snapshots(workspace_id,task_id,revision,snapshot,sha256,approved,created_at) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision, payload, snapshot.SHA256, !snapshot.ApprovalRequired, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return GeneratedSnapshot{}, err
	}
	if tag.RowsAffected() == 0 {
		existing, getErr := r.GetGenerated(ctx, snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision)
		if getErr != nil {
			return GeneratedSnapshot{}, getErr
		}
		if existing.Snapshot.SHA256 != snapshot.SHA256 {
			return GeneratedSnapshot{}, ErrRevisionConflict
		}
		return existing, nil
	}
	return r.GetGenerated(ctx, snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision)
}

func (r *PostgresRepository) GetGenerated(ctx context.Context, workspaceID, taskID string, revision uint64) (GeneratedSnapshot, error) {
	if r == nil || r.pool == nil || workspaceID == "" || taskID == "" || revision == 0 {
		return GeneratedSnapshot{}, ErrInvalid
	}
	return scanGenerated(r.pool.QueryRow(ctx, `SELECT snapshot,approved,approved_by,approved_at,created_at FROM workflow_generated_flow_snapshots WHERE workspace_id=$1 AND task_id=$2 AND revision=$3`, workspaceID, taskID, revision))
}

func (r *PostgresRepository) ListGenerated(ctx context.Context, workspaceID, taskID string) ([]GeneratedSnapshot, error) {
	if r == nil || r.pool == nil || workspaceID == "" || taskID == "" {
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT snapshot,approved,approved_by,approved_at,created_at FROM workflow_generated_flow_snapshots WHERE workspace_id=$1 AND task_id=$2 ORDER BY revision`, workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []GeneratedSnapshot{}
	for rows.Next() {
		value, err := scanGenerated(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) ApproveGenerated(ctx context.Context, request ApproveRequest) (GeneratedSnapshot, error) {
	if r == nil || r.pool == nil || request.WorkspaceID == "" || request.TaskID == "" || request.Revision == 0 || strings.TrimSpace(request.ApprovedBy) == "" || !validSHA(request.ExpectedSHA256) {
		return GeneratedSnapshot{}, ErrInvalid
	}
	tag, err := r.pool.Exec(ctx, `UPDATE workflow_generated_flow_snapshots SET approved=true,approved_by=$5,approved_at=$6 WHERE workspace_id=$1 AND task_id=$2 AND revision=$3 AND sha256=$4 AND approved=false`, request.WorkspaceID, request.TaskID, request.Revision, request.ExpectedSHA256, strings.TrimSpace(request.ApprovedBy), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return GeneratedSnapshot{}, err
	}
	if tag.RowsAffected() == 0 {
		value, getErr := r.GetGenerated(ctx, request.WorkspaceID, request.TaskID, request.Revision)
		if getErr != nil {
			return GeneratedSnapshot{}, getErr
		}
		if value.Snapshot.SHA256 != request.ExpectedSHA256 {
			return GeneratedSnapshot{}, ErrRevisionConflict
		}
		return value, nil
	}
	return r.GetGenerated(ctx, request.WorkspaceID, request.TaskID, request.Revision)
}

func scanGenerated(row interface{ Scan(...any) error }) (GeneratedSnapshot, error) {
	var value GeneratedSnapshot
	var raw []byte
	if err := row.Scan(&raw, &value.Approved, &value.ApprovedBy, &value.ApprovedAt, &value.CreatedAt); errors.Is(err, pgx.ErrNoRows) {
		return GeneratedSnapshot{}, ErrNotFound
	} else if err != nil {
		return GeneratedSnapshot{}, err
	}
	if err := json.Unmarshal(raw, &value.Snapshot); err != nil {
		return GeneratedSnapshot{}, err
	}
	if !validGenerated(value.Snapshot) {
		return GeneratedSnapshot{}, ErrInvalid
	}
	value.Scope, value.Snapshot = ScopeWorkspace, cloneSnapshot(value.Snapshot)
	return value, nil
}

var _ flowplanner.PlanningStore = (*PostgresRepository)(nil)
var _ flowplanner.PlanningStore = (*Registry)(nil)
var _ GeneratedStore = (*PostgresRepository)(nil)
var _ GeneratedStore = (*Registry)(nil)
