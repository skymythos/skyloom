package planningstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/state"
	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) BeginPlanning(ctx context.Context, input planningstate.BeginRequest) (planningstate.Request, error) {
	return r.mutatePlanning(ctx, input.WorkspaceID, input.RequestID, true, func(value *planningstate.Request) error { return beginPlanning(value, input) }, nil)
}
func (r *PostgresRepository) SavePlanningCheckpoint(ctx context.Context, input planningstate.CheckpointRequest) (planningstate.Request, error) {
	return r.mutatePlanning(ctx, input.WorkspaceID, input.RequestID, false, func(value *planningstate.Request) error { return checkpointPlanning(value, input) }, nil)
}
func (r *PostgresRepository) CancelPlanning(ctx context.Context, workspaceID, requestID string) (planningstate.Request, error) {
	return r.mutatePlanning(ctx, workspaceID, requestID, false, cancelPlanning, nil)
}

// CommitPlanning 的事务成功点同时包含 Snapshot、receipt、请求终态和 outbox；Commit 返回网络错误时只能查询回执，不能重生成。
func (r *PostgresRepository) CommitPlanning(ctx context.Context, input planningstate.CommitRequest, snapshot flowplanner.Snapshot) (planningstate.Receipt, error) {
	value, err := r.mutatePlanning(ctx, input.WorkspaceID, input.RequestID, false, func(value *planningstate.Request) error { return commitPlanning(value, input, snapshot, time.Now()) }, &snapshot)
	if err != nil {
		return planningstate.Receipt{}, err
	}
	return *value.Receipt, nil
}
func (r *PostgresRepository) GetPlanning(ctx context.Context, workspaceID, requestID string) (planningstate.Request, error) {
	var raw []byte
	err := r.pool.QueryRow(ctx, `SELECT record FROM workflow_planning_requests WHERE workspace_id=$1 AND request_id=$2`, workspaceID, requestID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return planningstate.Request{}, ErrNotFound
	}
	if err != nil {
		return planningstate.Request{}, fmt.Errorf("%w: %w", planningstate.ErrCommitUnknown, err)
	}
	var value planningstate.Request
	err = json.Unmarshal(raw, &value)
	return value, err
}

func (r *PostgresRepository) mutatePlanning(ctx context.Context, workspaceID, requestID string, create bool, mutate func(*planningstate.Request) error, snapshot *flowplanner.Snapshot) (planningstate.Request, error) {
	if workspaceID == "" || requestID == "" {
		return planningstate.Request{}, ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return planningstate.Request{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if create {
		_, err = tx.Exec(ctx, `INSERT INTO workflow_planning_requests(workspace_id,request_id,record) VALUES($1,$2,'{}'::jsonb) ON CONFLICT DO NOTHING`, workspaceID, requestID)
		if err != nil {
			return planningstate.Request{}, err
		}
	}
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT record FROM workflow_planning_requests WHERE workspace_id=$1 AND request_id=$2 FOR UPDATE`, workspaceID, requestID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return planningstate.Request{}, ErrNotFound
	}
	if err != nil {
		return planningstate.Request{}, err
	}
	var current planningstate.Request
	if err = json.Unmarshal(raw, &current); err != nil {
		return planningstate.Request{}, err
	}
	alreadyCommitted := current.Receipt != nil
	if err = mutate(&current); err != nil {
		return planningstate.Request{}, err
	}
	if snapshot != nil && !alreadyCommitted {
		if err = r.savePlanningSnapshot(ctx, tx, *snapshot, current.Receipt.CommittedAt); err != nil {
			return planningstate.Request{}, err
		}
	}
	raw, err = json.Marshal(current)
	if err != nil {
		return planningstate.Request{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE workflow_planning_requests SET record=$3 WHERE workspace_id=$1 AND request_id=$2`, workspaceID, requestID, raw)
	if err != nil {
		return planningstate.Request{}, err
	}
	if snapshot != nil && !alreadyCommitted {
		receipt, marshalErr := json.Marshal(current.Receipt)
		if marshalErr != nil {
			return planningstate.Request{}, marshalErr
		}
		_, err = tx.Exec(ctx, `INSERT INTO workflow_planning_outbox(event_id,workspace_id,request_id,receipt) VALUES($1,$2,$3,$4)`, current.Receipt.EventID, workspaceID, requestID, receipt)
		if err != nil {
			return planningstate.Request{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return planningstate.Request{}, fmt.Errorf("%w: %w", planningstate.ErrCommitUnknown, err)
	}
	return current, nil
}

func (r *PostgresRepository) savePlanningSnapshot(ctx context.Context, tx pgx.Tx, snapshot flowplanner.Snapshot, createdAt string) error {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workflow_generated_flow_snapshots(workspace_id,task_id,revision,snapshot,sha256,approved,created_at) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision, raw, snapshot.SHA256, !snapshot.ApprovalRequired, createdAt)
	if err != nil {
		return err
	}
	var digest string
	err = tx.QueryRow(ctx, `SELECT sha256 FROM workflow_generated_flow_snapshots WHERE workspace_id=$1 AND task_id=$2 AND revision=$3`, snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision).Scan(&digest)
	if err != nil {
		return err
	}
	if digest != snapshot.SHA256 {
		return ErrRevisionConflict
	}
	return nil
}

// LoadPlanningSnapshot 只接受与持久快照摘要匹配的回执，避免恢复时取到不同修订。
func (r *PostgresRepository) LoadPlanningSnapshot(ctx context.Context, receipt planningstate.Receipt) (flowplanner.Snapshot, error) {
	value, err := r.GetGenerated(ctx, receipt.WorkspaceID, receipt.TaskID, receipt.SnapshotRevision)
	if err != nil {
		return flowplanner.Snapshot{}, err
	}
	if value.Snapshot.SHA256 != receipt.SnapshotSHA256 {
		return flowplanner.Snapshot{}, ErrRevisionConflict
	}
	return value.Snapshot, nil
}
func (r *Registry) LoadPlanningSnapshot(ctx context.Context, receipt planningstate.Receipt) (flowplanner.Snapshot, error) {
	value, err := r.GetGenerated(ctx, receipt.WorkspaceID, receipt.TaskID, receipt.SnapshotRevision)
	if err != nil {
		return flowplanner.Snapshot{}, err
	}
	if value.Snapshot.SHA256 != receipt.SnapshotSHA256 {
		return flowplanner.Snapshot{}, ErrRevisionConflict
	}
	return value.Snapshot, nil
}
