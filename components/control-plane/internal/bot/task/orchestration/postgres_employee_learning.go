package remotetask

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TaskEmployeeLearningRef is a durable terminal Task locator, not a copy of
// a WorkNode result. Each consumer rereads the frozen Task snapshot and owner.
type TaskEmployeeLearningRef struct {
	TaskID              string
	WorkspaceID         string
	UserID              string
	ExecutionGeneration int
	LeaseToken          string
	Attempts            int
}

func (r *PostgresRepository) SaveTerminalWithLearning(ctx context.Context, record persistedRecord, expected uint64, snapshot TaskSnapshot, contribution *TaskMemoryContributionDelivery) (persistedRecord, error) {
	if r == nil || r.pool == nil || record.TerminalAt == nil || record.ActiveExecutionGeneration < 1 ||
		snapshot.TaskID != record.TaskID || snapshot.WorkspaceID != record.WorkspaceID || snapshot.CreatedByUserID != record.Request.CreatedByUserID || snapshot.ExecutionGeneration != record.ActiveExecutionGeneration ||
		snapshot.Status != TaskCompleted && snapshot.Status != TaskFailed && snapshot.Status != TaskCanceled {
		return persistedRecord{}, errRecordConflict
	}
	if contribution != nil && (contribution.TaskID != record.TaskID || contribution.WorkspaceID != record.WorkspaceID || contribution.UserID != record.Request.CreatedByUserID || contribution.ExecutionGeneration != record.ActiveExecutionGeneration || len(contribution.Artifacts) == 0) {
		return persistedRecord{}, errRecordConflict
	}
	snapshotPayload, err := json.Marshal(snapshot)
	if err != nil {
		return persistedRecord{}, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return persistedRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	saved, err := saveTerminalTaskRecord(ctx, tx, record, expected)
	if err != nil {
		return persistedRecord{}, err
	}
	if err = insertTaskEmployeeLearningRef(ctx, tx, saved); err != nil {
		return persistedRecord{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO task_terminal_learning_snapshots(task_id,execution_generation,snapshot)
VALUES($1,$2,$3) ON CONFLICT(task_id,execution_generation) DO NOTHING`, record.TaskID, record.ActiveExecutionGeneration, snapshotPayload); err != nil {
		return persistedRecord{}, err
	}
	if contribution != nil {
		payload, marshalErr := json.Marshal(contribution)
		if marshalErr != nil {
			return persistedRecord{}, marshalErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO task_memory_contribution_outbox
(id,task_id,workspace_id,user_id,flow_id,execution_generation,payload,state,attempts,available_at,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,'pending',0,clock_timestamp(),clock_timestamp(),clock_timestamp())
ON CONFLICT(task_id,execution_generation) DO NOTHING`, contribution.ID, contribution.TaskID, contribution.WorkspaceID, contribution.UserID, contribution.FlowID, contribution.ExecutionGeneration, payload); err != nil {
			return persistedRecord{}, err
		}
	}
	if err = enqueueTerminalNotification(ctx, tx, saved); err != nil {
		return persistedRecord{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return persistedRecord{}, err
	}
	return saved, nil
}

func (r *PostgresRepository) TaskLearningSnapshot(ctx context.Context, workspaceID, taskID string, generation int) (TaskSnapshot, error) {
	if r == nil || r.pool == nil || workspaceID == "" || taskID == "" || generation < 1 {
		return TaskSnapshot{}, errRecordConflict
	}
	var raw []byte
	err := r.pool.QueryRow(ctx, `SELECT s.snapshot FROM task_resolved_learning_snapshots s
JOIN task_orchestration_records r ON r.task_id=s.task_id
WHERE s.task_id=$1 AND s.execution_generation=$2 AND r.workspace_id=$3`, taskID, generation, workspaceID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return TaskSnapshot{}, ErrTaskNotFound
	}
	if err != nil {
		return TaskSnapshot{}, err
	}
	var snapshot TaskSnapshot
	if json.Unmarshal(raw, &snapshot) != nil || snapshot.TaskID != taskID || snapshot.WorkspaceID != workspaceID || snapshot.ExecutionGeneration != generation || snapshot.Status != TaskCompleted && snapshot.Status != TaskFailed && snapshot.Status != TaskCanceled {
		return TaskSnapshot{}, errRecordConflict
	}
	return snapshot, nil
}

// HistoricalTaskLearningSnapshots includes every terminal execution generation,
// including generations no longer represented by the live Task route.
func (r *PostgresRepository) HistoricalTaskLearningSnapshots(ctx context.Context, workspaceID string) ([]TaskSnapshot, error) {
	if r == nil || r.pool == nil || workspaceID == "" {
		return nil, errRecordConflict
	}
	rows, err := r.pool.Query(ctx, `SELECT s.task_id,s.execution_generation,s.snapshot FROM task_resolved_learning_snapshots s
JOIN task_orchestration_records r ON r.task_id=s.task_id WHERE r.workspace_id=$1
ORDER BY s.task_id,s.execution_generation`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	snapshots := []TaskSnapshot{}
	for rows.Next() {
		var taskID string
		var generation int
		var raw []byte
		if err = rows.Scan(&taskID, &generation, &raw); err != nil {
			return nil, err
		}
		var snapshot TaskSnapshot
		if json.Unmarshal(raw, &snapshot) != nil || snapshot.TaskID != taskID || snapshot.WorkspaceID != workspaceID || snapshot.ExecutionGeneration != generation || snapshot.Status != TaskCompleted && snapshot.Status != TaskFailed && snapshot.Status != TaskCanceled {
			return nil, errRecordConflict
		}
		snapshots = append(snapshots, snapshot)
	}
	return snapshots, rows.Err()
}

func saveTerminalTaskRecord(ctx context.Context, tx pgx.Tx, record persistedRecord, expected uint64) (persistedRecord, error) {
	payload, err := taskRecordPayload(normalizePersistedRecord(record))
	if err != nil {
		return persistedRecord{}, err
	}
	saved, err := scanTaskRecord(tx.QueryRow(ctx, `UPDATE task_orchestration_records SET
workspace_id=$2,sandbox_id=$3,revision=revision+1,status=$4,runtime_generation=$5,active_execution_generation=$6,payload=$7,updated_at=now()
WHERE task_id=$1 AND revision=$8 RETURNING `+taskRecordColumns,
		record.TaskID, record.WorkspaceID, record.SandboxID, recordStatus(record), record.RuntimeGeneration, record.ActiveExecutionGeneration, payload, expected))
	if errors.Is(err, errRecordNotFound) {
		return persistedRecord{}, errRecordConflict
	}
	if err != nil {
		return persistedRecord{}, fmt.Errorf("save terminal Task orchestration record: %w", err)
	}
	return saved, nil
}

func insertTaskEmployeeLearningRef(ctx context.Context, tx pgx.Tx, record persistedRecord) error {
	if record.TerminalAt == nil || record.Request.CreatedByUserID == "" || record.ActiveExecutionGeneration < 1 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO task_employee_learning_refs(task_id,execution_generation,workspace_id,user_id)
VALUES($1,$2,$3,$4) ON CONFLICT(task_id,execution_generation) DO NOTHING`, record.TaskID, record.ActiveExecutionGeneration, record.WorkspaceID, record.Request.CreatedByUserID)
	return err
}

func (r *PostgresRepository) ClaimTaskEmployeeLearning(ctx context.Context, limit int, lease time.Duration) ([]TaskEmployeeLearningRef, error) {
	if r == nil || r.pool == nil || limit < 1 || limit > 100 || lease < time.Minute || lease > time.Hour {
		return nil, errRecordConflict
	}
	token := uuid.NewString()
	rows, err := r.pool.Query(ctx, `WITH candidates AS (
SELECT task_id,execution_generation FROM task_employee_learning_refs
WHERE (state='pending' AND available_at<=clock_timestamp()) OR (state='leased' AND lease_until<=clock_timestamp())
ORDER BY available_at,task_id,execution_generation FOR UPDATE SKIP LOCKED LIMIT $1
), claimed AS (
UPDATE task_employee_learning_refs r
SET state='leased',lease_token=$2,lease_until=clock_timestamp()+($3::bigint * interval '1 microsecond'),updated_at=clock_timestamp()
FROM candidates c WHERE r.task_id=c.task_id AND r.execution_generation=c.execution_generation
RETURNING r.task_id,r.workspace_id,r.user_id,r.execution_generation,r.lease_token,r.attempts
) SELECT task_id,workspace_id,user_id,execution_generation,lease_token,attempts FROM claimed`, limit, token, lease.Microseconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := []TaskEmployeeLearningRef{}
	for rows.Next() {
		var ref TaskEmployeeLearningRef
		if err = rows.Scan(&ref.TaskID, &ref.WorkspaceID, &ref.UserID, &ref.ExecutionGeneration, &ref.LeaseToken, &ref.Attempts); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func (r *PostgresRepository) CompleteTaskEmployeeLearning(ctx context.Context, ref TaskEmployeeLearningRef) error {
	if r == nil || r.pool == nil || ref.TaskID == "" || ref.LeaseToken == "" || ref.ExecutionGeneration < 1 {
		return errRecordConflict
	}
	tag, err := r.pool.Exec(ctx, `UPDATE task_employee_learning_refs SET state='succeeded',lease_token=NULL,lease_until=NULL,updated_at=clock_timestamp()
WHERE task_id=$1 AND execution_generation=$2 AND state='leased' AND lease_token=$3`, ref.TaskID, ref.ExecutionGeneration, ref.LeaseToken)
	if err == nil && tag.RowsAffected() != 1 {
		return errRecordConflict
	}
	return err
}

func (r *PostgresRepository) RetryTaskEmployeeLearning(ctx context.Context, ref TaskEmployeeLearningRef, delay time.Duration) error {
	if r == nil || r.pool == nil || ref.TaskID == "" || ref.LeaseToken == "" || ref.ExecutionGeneration < 1 || delay < 0 || delay > 24*time.Hour {
		return errRecordConflict
	}
	tag, err := r.pool.Exec(ctx, `UPDATE task_employee_learning_refs
SET state='pending',attempts=attempts+1,available_at=clock_timestamp()+($4::bigint * interval '1 microsecond'),lease_token=NULL,lease_until=NULL,updated_at=clock_timestamp()
WHERE task_id=$1 AND execution_generation=$2 AND state='leased' AND lease_token=$3`, ref.TaskID, ref.ExecutionGeneration, ref.LeaseToken, delay.Microseconds())
	if err == nil && tag.RowsAffected() != 1 {
		return errRecordConflict
	}
	return err
}

//go:embed migrations/009_task_terminal_notifications.sql
var taskTerminalNotificationsMigration string

func (r *PostgresRepository) migrateTerminalNotifications(ctx context.Context) error {
	_, err := r.query.Exec(ctx, taskTerminalNotificationsMigration)
	return err
}

type terminalDelivery struct {
	event   TaskTerminalNotification
	lease   string
	id      string
	current bool
}

type terminalNotificationStore interface {
	claimTerminalNotification(context.Context) (terminalDelivery, error)
	settleTerminalNotification(context.Context, terminalDelivery, bool) error
}

func enqueueTerminalNotification(ctx context.Context, tx pgx.Tx, r persistedRecord) error {
	if r.Request.CreatedByUserID == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO task_terminal_notifications(task_id,execution_generation,delivery_id)
 VALUES ($1,$2,$3) ON CONFLICT(task_id,execution_generation) DO NOTHING`, r.TaskID, r.ActiveExecutionGeneration, uuid.NewString())
	return err
}

func (r *PostgresRepository) claimTerminalNotification(ctx context.Context) (terminalDelivery, error) {
	const sql = `WITH due AS (
 SELECT task_id,execution_generation FROM task_terminal_notifications
 WHERE delivered_at IS NULL AND available_at<=clock_timestamp()
 ORDER BY available_at,task_id,execution_generation LIMIT 1 FOR UPDATE SKIP LOCKED
 ), claimed AS (
 UPDATE task_terminal_notifications n
 SET lease_token=$1,available_at=clock_timestamp()+interval '45 seconds',attempts=attempts+1
 FROM due WHERE n.task_id=due.task_id AND n.execution_generation=due.execution_generation
 RETURNING n.task_id,n.execution_generation,n.delivery_id
 )
 SELECT c.delivery_id::text, c.task_id, r.workspace_id,
    COALESCE(s.snapshot->>'createdByUserId',''),COALESCE(s.snapshot->>'title',''),s.snapshot->>'status',
    COALESCE(r.active_execution_generation=c.execution_generation AND r.status<>'deleting'
      AND r.payload#>>'{request,createdByUserId}'=s.snapshot->>'createdByUserId'
      AND r.workspace_id=s.snapshot->>'workspaceId' AND c.task_id=s.snapshot->>'taskId',false)
 FROM claimed c JOIN task_terminal_learning_snapshots s USING(task_id,execution_generation)
 JOIN task_orchestration_records r USING(task_id)`
	d := terminalDelivery{lease: uuid.NewString()}
	e := &d.event
	err := r.query.QueryRow(ctx, sql, d.lease).Scan(&d.id, &e.TaskID, &e.WorkspaceID, &e.OwnerUserID, &e.Title, &e.Status, &d.current)
	if errors.Is(err, pgx.ErrNoRows) {
		return terminalDelivery{}, nil
	}
	if err != nil {
		return terminalDelivery{}, err
	}
	e.SourceKey = "task-terminal:" + d.id
	return d, nil
}

func (r *PostgresRepository) settleTerminalNotification(ctx context.Context, d terminalDelivery, done bool) error {
	tag, err := r.query.Exec(ctx, `UPDATE task_terminal_notifications
 SET lease_token=NULL,delivered_at=CASE WHEN $3 THEN clock_timestamp() END,
     available_at=clock_timestamp()+make_interval(secs=>LEAST(900,5*power(2,LEAST(8,attempts))))
 WHERE delivery_id=$1 AND lease_token=$2 AND delivered_at IS NULL`, d.id, d.lease, done)
	if err == nil && tag.RowsAffected() != 1 {
		return errRecordConflict
	}
	return err
}
