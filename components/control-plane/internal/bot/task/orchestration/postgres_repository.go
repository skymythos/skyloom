package remotetask

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	workflowmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/workflow"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_task_orchestration_records.sql
var taskOrchestrationMigration string

//go:embed migrations/002_task_creation_jobs.sql
var taskCreationJobsMigration string

//go:embed migrations/003_task_memory_contribution_outbox.sql
var taskMemoryContributionMigration string

//go:embed migrations/004_cancel_task_creation.sql
var taskCreationCancelMigration string

//go:embed migrations/005_task_memory_contribution_receipt.sql
var taskMemoryContributionReceiptMigration string

//go:embed migrations/006_task_employee_learning_refs.sql
var taskEmployeeLearningRefsMigration string

//go:embed migrations/007_task_employee_learning_credentials.sql
var taskEmployeeLearningCredentialsMigration string

//go:embed migrations/008_task_learning_generation_proofs.sql
var taskLearningGenerationProofsMigration string

type taskRecordQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// PostgresRepository persists the control-plane Task orchestration aggregate.
// The JSONB payload preserves the current domain representation while the
// identity, status, generation and CAS fields remain independently queryable.
type PostgresRepository struct {
	pool  *pgxpool.Pool
	query taskRecordQuerier
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("task orchestration PostgreSQL pool is required")
	}
	return &PostgresRepository{pool: pool, query: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if r == nil || r.query == nil {
		return errors.New("task orchestration PostgreSQL repository is unavailable")
	}
	if _, err := r.query.Exec(ctx, taskOrchestrationMigration); err != nil {
		return fmt.Errorf("migrate task orchestration repository: %w", err)
	}
	if _, err := r.query.Exec(ctx, taskCreationJobsMigration); err != nil {
		return fmt.Errorf("migrate task creation jobs: %w", err)
	}
	if _, err := r.query.Exec(ctx, taskMemoryContributionMigration); err != nil {
		return fmt.Errorf("migrate Task Memory Contribution outbox: %w", err)
	}
	if _, err := r.query.Exec(ctx, taskCreationCancelMigration); err != nil {
		return fmt.Errorf("migrate task creation cancellation: %w", err)
	}
	if _, err := r.query.Exec(ctx, taskMemoryContributionReceiptMigration); err != nil {
		return fmt.Errorf("migrate Task Memory Contribution receipt: %w", err)
	}
	if _, err := r.query.Exec(ctx, taskEmployeeLearningRefsMigration); err != nil {
		return fmt.Errorf("migrate Task employee learning references: %w", err)
	}
	if _, err := r.query.Exec(ctx, taskEmployeeLearningCredentialsMigration); err != nil {
		return fmt.Errorf("migrate Task employee learning credentials: %w", err)
	}
	if _, err := r.query.Exec(ctx, taskLearningGenerationProofsMigration); err != nil {
		return fmt.Errorf("migrate historical Task learning generations: %w", err)
	}
	return r.migrateTaskObservation(ctx)
}

const taskRecordColumns = "task_id,workspace_id,sandbox_id,revision,status,runtime_generation,active_execution_generation,payload"

type taskRecordScanner interface{ Scan(...any) error }

func scanTaskRecord(row taskRecordScanner) (persistedRecord, error) {
	var (
		record                              persistedRecord
		taskID, workspaceID, sandboxID      string
		status                              string
		revision                            uint64
		runtimeGeneration, activeGeneration int
		payload                             []byte
	)
	if err := row.Scan(&taskID, &workspaceID, &sandboxID, &revision, &status, &runtimeGeneration, &activeGeneration, &payload); errors.Is(err, pgx.ErrNoRows) {
		return persistedRecord{}, errRecordNotFound
	} else if err != nil {
		return persistedRecord{}, err
	}
	if err := decodePersistedJSON(payload, &record); err != nil {
		return persistedRecord{}, fmt.Errorf("decode task orchestration record %s: %w", taskID, err)
	}
	record = normalizePersistedRecord(record)
	if record.TaskID != taskID || record.WorkspaceID != workspaceID || record.SandboxID != sandboxID || recordStatus(record) != status || record.RuntimeGeneration != runtimeGeneration || record.ActiveExecutionGeneration != activeGeneration {
		return persistedRecord{}, fmt.Errorf("task orchestration record %s column and payload mismatch", taskID)
	}
	record.Revision = revision
	return record, nil
}

func decodePersistedJSON(content []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func taskRecordPayload(record persistedRecord) ([]byte, error) {
	record = normalizePersistedRecord(record)
	return json.Marshal(record)
}

func (r *PostgresRepository) List(ctx context.Context) ([]persistedRecord, error) {
	rows, err := r.query.Query(ctx, "SELECT "+taskRecordColumns+" FROM task_orchestration_records ORDER BY created_at DESC,task_id DESC")
	if err != nil {
		return nil, fmt.Errorf("list task orchestration records: %w", err)
	}
	defer rows.Close()
	records := []persistedRecord{}
	for rows.Next() {
		record, scanErr := scanTaskRecord(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate task orchestration records: %w", err)
	}
	return records, nil
}

func (r *PostgresRepository) Get(ctx context.Context, taskID string) (persistedRecord, error) {
	record, err := scanTaskRecord(r.query.QueryRow(ctx, "SELECT "+taskRecordColumns+" FROM task_orchestration_records WHERE task_id=$1", strings.TrimSpace(taskID)))
	if errors.Is(err, errRecordNotFound) {
		return persistedRecord{}, errRecordNotFound
	}
	if err != nil {
		return persistedRecord{}, fmt.Errorf("get task orchestration record: %w", err)
	}
	return record, nil
}

func (r *PostgresRepository) Create(ctx context.Context, record persistedRecord) (persistedRecord, error) {
	record = normalizePersistedRecord(record)
	payload, err := taskRecordPayload(record)
	if err != nil {
		return persistedRecord{}, err
	}
	saved, err := scanTaskRecord(r.query.QueryRow(ctx, `INSERT INTO task_orchestration_records
(task_id,workspace_id,sandbox_id,revision,status,runtime_generation,active_execution_generation,payload)
VALUES ($1,$2,$3,1,$4,$5,$6,$7) ON CONFLICT DO NOTHING RETURNING `+taskRecordColumns,
		record.TaskID, record.WorkspaceID, record.SandboxID, recordStatus(record), record.RuntimeGeneration, record.ActiveExecutionGeneration, payload))
	if errors.Is(err, errRecordNotFound) {
		return persistedRecord{}, errRecordConflict
	}
	if err != nil {
		return persistedRecord{}, fmt.Errorf("create task orchestration record: %w", err)
	}
	return saved, nil
}

func (r *PostgresRepository) Save(ctx context.Context, record persistedRecord, expected uint64) (persistedRecord, error) {
	record = normalizePersistedRecord(record)
	payload, err := taskRecordPayload(record)
	if err != nil {
		return persistedRecord{}, err
	}
	saved, err := scanTaskRecord(r.query.QueryRow(ctx, `UPDATE task_orchestration_records SET
workspace_id=$2,sandbox_id=$3,revision=revision+1,status=$4,runtime_generation=$5,active_execution_generation=$6,payload=$7,updated_at=now()
WHERE task_id=$1 AND revision=$8 RETURNING `+taskRecordColumns,
		record.TaskID, record.WorkspaceID, record.SandboxID, recordStatus(record), record.RuntimeGeneration, record.ActiveExecutionGeneration, payload, expected))
	if errors.Is(err, errRecordNotFound) {
		return persistedRecord{}, errRecordConflict
	}
	if err != nil {
		return persistedRecord{}, fmt.Errorf("save task orchestration record: %w", err)
	}
	return saved, nil
}

func (r *PostgresRepository) SaveTerminalWithMemoryContribution(ctx context.Context, record persistedRecord, expected uint64, delivery TaskMemoryContributionDelivery) (persistedRecord, error) {
	if r == nil || r.pool == nil || delivery.ID == "" || delivery.TaskID != record.TaskID || delivery.WorkspaceID != record.WorkspaceID || delivery.UserID != record.Request.CreatedByUserID || delivery.ExecutionGeneration < 1 || len(delivery.Artifacts) == 0 {
		return persistedRecord{}, errRecordConflict
	}
	payload, err := taskRecordPayload(normalizePersistedRecord(record))
	if err != nil {
		return persistedRecord{}, err
	}
	deliveryPayload, err := json.Marshal(delivery)
	if err != nil {
		return persistedRecord{}, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return persistedRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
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
	now := time.Now().UTC()
	if _, err = tx.Exec(ctx, `INSERT INTO task_memory_contribution_outbox
(id,task_id,workspace_id,user_id,flow_id,execution_generation,payload,state,attempts,available_at,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,'pending',0,$8,$8,$8)
ON CONFLICT(task_id,execution_generation) DO NOTHING`, delivery.ID, delivery.TaskID, delivery.WorkspaceID, delivery.UserID, delivery.FlowID, delivery.ExecutionGeneration, deliveryPayload, now); err != nil {
		return persistedRecord{}, fmt.Errorf("enqueue Task Memory Contribution: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return persistedRecord{}, err
	}
	return saved, nil
}

func (r *PostgresRepository) ClaimTaskMemoryContributions(ctx context.Context, owner string, limit uint, lease time.Duration, now time.Time) ([]TaskMemoryContributionDelivery, error) {
	rows, err := r.pool.Query(ctx, `WITH candidates AS (
SELECT id FROM task_memory_contribution_outbox
WHERE (state='pending' AND available_at <= $1) OR (state='leased' AND lease_until <= $1)
ORDER BY created_at,id FOR UPDATE SKIP LOCKED LIMIT $2
), claimed AS (
UPDATE task_memory_contribution_outbox o SET state='leased',lease_owner=$3,lease_until=$4,updated_at=$1
FROM candidates c WHERE o.id=c.id RETURNING o.payload,o.attempts,o.receipt
) SELECT payload,attempts,receipt FROM claimed`, now, limit, owner, now.Add(lease))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []TaskMemoryContributionDelivery{}
	for rows.Next() {
		var payload, receiptJSON []byte
		var attempts uint
		if err = rows.Scan(&payload, &attempts, &receiptJSON); err != nil {
			return nil, err
		}
		var value TaskMemoryContributionDelivery
		if err = decodePersistedJSON(payload, &value); err != nil {
			return nil, err
		}
		if err = decodePersistedJSON(receiptJSON, &value.Receipt); err != nil {
			return nil, err
		}
		value.Attempts = attempts
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) CompleteTaskMemoryContribution(ctx context.Context, id, owner string, now time.Time) error {
	tag, err := r.pool.Exec(ctx, "UPDATE task_memory_contribution_outbox SET state='succeeded',lease_owner=NULL,lease_until=NULL,last_error=NULL,updated_at=$3 WHERE id=$1 AND state='leased' AND lease_owner=$2", id, owner, now)
	if err == nil && tag.RowsAffected() == 0 {
		return errRecordConflict
	}
	return err
}

func (r *PostgresRepository) CompleteTaskMemoryContributionWithReceipt(ctx context.Context, id, owner string, now time.Time, receipt workflowmemory.CaptureReceipt) error {
	metadata, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	tag, err := r.pool.Exec(ctx, "UPDATE task_memory_contribution_outbox SET state='succeeded',receipt=$4,lease_owner=NULL,lease_until=NULL,last_error=NULL,updated_at=$3 WHERE id=$1 AND state='leased' AND lease_owner=$2", id, owner, now, metadata)
	if err == nil && tag.RowsAffected() == 0 {
		return errRecordConflict
	}
	return err
}

func (r *PostgresRepository) RetryTaskMemoryContribution(ctx context.Context, id, owner, message string, availableAt time.Time, dead bool) error {
	state := "pending"
	if dead {
		state = "dead"
	}
	tag, err := r.pool.Exec(ctx, "UPDATE task_memory_contribution_outbox SET state=$3,attempts=attempts+1,available_at=$4,lease_owner=NULL,lease_until=NULL,last_error=$5,updated_at=$4 WHERE id=$1 AND state='leased' AND lease_owner=$2", id, owner, state, availableAt, boundedTaskMemoryError(errors.New(message)))
	if err == nil && tag.RowsAffected() == 0 {
		return errRecordConflict
	}
	return err
}

func (r *PostgresRepository) RetryTaskMemoryContributionWithReceipt(ctx context.Context, id, owner, message string, availableAt time.Time, dead bool, receipt workflowmemory.CaptureReceipt) error {
	state := "pending"
	if dead {
		state = "dead"
	}
	metadata, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	tag, err := r.pool.Exec(ctx, "UPDATE task_memory_contribution_outbox SET state=$3,attempts=attempts+1,available_at=$4,lease_owner=NULL,lease_until=NULL,last_error=$5,receipt=$6,updated_at=$4 WHERE id=$1 AND state='leased' AND lease_owner=$2", id, owner, state, availableAt, boundedTaskMemoryError(errors.New(message)), metadata)
	if err == nil && tag.RowsAffected() == 0 {
		return errRecordConflict
	}
	return err
}

// RetryFailedTaskMemoryContribution 重启已失败的经验投递，保留同一 payload、稳定幂等键与已保存回执。
func (r *PostgresRepository) RetryFailedTaskMemoryContribution(ctx context.Context, taskID string, generation int, key string, now time.Time) error {
	if taskID == "" || generation < 1 || key == "" {
		return errRecordConflict
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var activeGeneration int
	err = tx.QueryRow(ctx, "SELECT active_execution_generation FROM task_orchestration_records WHERE task_id=$1 FOR UPDATE", taskID).Scan(&activeGeneration)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && activeGeneration != generation {
		return errRecordConflict
	}
	if err != nil {
		return err
	}
	var state, priorKey string
	err = tx.QueryRow(ctx, "SELECT state,COALESCE(retry_key,'') FROM task_memory_contribution_outbox WHERE task_id=$1 AND execution_generation=$2 FOR UPDATE", taskID, generation).Scan(&state, &priorKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return errRecordConflict
	}
	if err != nil {
		return err
	}
	if priorKey == key {
		return tx.Commit(ctx)
	}
	if state != "dead" {
		return errRecordConflict
	}
	tag, err := tx.Exec(ctx, "UPDATE task_memory_contribution_outbox SET state='pending',attempts=0,available_at=$3,lease_owner=NULL,lease_until=NULL,last_error=NULL,retry_key=$4,updated_at=$3 WHERE task_id=$1 AND execution_generation=$2 AND state='dead'", taskID, generation, now, key)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errRecordConflict
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) GetTaskMemoryContributionStatus(ctx context.Context, taskID string, generation int) (*MemoryContributionStatus, error) {
	var state, lastError string
	var attempts uint
	var updatedAt time.Time
	var receiptJSON []byte
	err := r.query.QueryRow(ctx, `SELECT state,attempts,COALESCE(last_error,''),updated_at,receipt FROM task_memory_contribution_outbox WHERE task_id=$1 AND execution_generation=$2`, taskID, generation).Scan(&state, &attempts, &lastError, &updatedAt, &receiptJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var receipt workflowmemory.CaptureReceipt
	if err = decodePersistedJSON(receiptJSON, &receipt); err != nil {
		return nil, err
	}
	status := map[string]string{"pending": "pending", "leased": "processing", "succeeded": "captured", "dead": "failed"}[state]
	results := make([]taskcontract.MemoryContributionResult, 0, len(receipt.Results))
	for _, result := range receipt.Results {
		results = append(results, taskcontract.MemoryContributionResult{ID: result.ID, Title: result.Title, Revision: result.Revision, State: result.State, Scope: result.Scope, ProjectID: result.ProjectID})
	}
	return &MemoryContributionStatus{Status: status, Attempts: attempts, Error: lastError, Disabled: receipt.Disabled, Results: results, UpdatedAt: updatedAt}, nil
}

func (r *PostgresRepository) Delete(ctx context.Context, taskID string, expected uint64) error {
	tag, err := r.query.Exec(ctx, "DELETE FROM task_orchestration_records WHERE task_id=$1 AND revision=$2", taskID, expected)
	if err != nil {
		return fmt.Errorf("delete task orchestration record: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errRecordConflict
	}
	return nil
}

const creationJobColumns = `run_id,task_id,workspace_id,created_by_user_id,idempotency_key,request_sha256,
state,step,attempts,available_at,lease_owner,lease_token,lease_until,checkpoint,
failure_code,failure_message,accepted_at,updated_at,completed_at`

func scanCreationJob(row taskRecordScanner) (creationJob, error) {
	var (
		job                    creationJob
		state                  string
		leaseOwner, leaseToken *string
		checkpoint             []byte
	)
	if err := row.Scan(
		&job.RunID, &job.TaskID, &job.WorkspaceID, &job.CreatedByUserID, &job.IdempotencyKey, &job.RequestSHA256,
		&state, &job.Step, &job.Attempts, &job.AvailableAt, &leaseOwner, &leaseToken, &job.LeaseUntil, &checkpoint,
		&job.FailureCode, &job.FailureMessage, &job.AcceptedAt, &job.UpdatedAt, &job.CompletedAt,
	); errors.Is(err, pgx.ErrNoRows) {
		return creationJob{}, errCreationJobUnavailable
	} else if err != nil {
		return creationJob{}, err
	}
	job.State = creationJobState(state)
	if leaseOwner != nil {
		job.LeaseOwner = *leaseOwner
	}
	if leaseToken != nil {
		job.LeaseToken = *leaseToken
	}
	job.Checkpoint = append(json.RawMessage(nil), checkpoint...)
	return job, nil
}

func validateCreationAccept(request creationAcceptRequest) error {
	record := request.Record
	if record.TaskID == "" || record.WorkspaceID == "" || record.SandboxID == "" || strings.TrimSpace(record.Request.CreatedByUserID) == "" {
		return errors.New("task creation record identity is required")
	}
	if strings.TrimSpace(request.RunID) == "" || strings.TrimSpace(request.IdempotencyKey) == "" {
		return errors.New("task creation run and idempotency key are required")
	}
	if !validCreationRequestSHA256(request.RequestSHA256) {
		return errors.New("task creation request SHA-256 is invalid")
	}
	actualSHA256, err := creationRequestSHA256(record.Request)
	if err != nil {
		return fmt.Errorf("hash task creation request: %w", err)
	}
	if actualSHA256 != request.RequestSHA256 {
		return errors.New("task creation request SHA-256 does not match the Task intent")
	}
	if strings.TrimSpace(request.InitialStep) == "" {
		return errors.New("task creation initial step is required")
	}
	if len(request.IdempotencyKey) > 256 || len(request.RunID) > 256 || len(request.InitialStep) > 128 {
		return errors.New("task creation identity or step is too long")
	}
	if len(request.InitialCheckpoint) > 1<<20 {
		return errors.New("task creation checkpoint exceeds 1 MiB")
	}
	if len(request.InitialCheckpoint) > 0 && !json.Valid(request.InitialCheckpoint) {
		return errors.New("task creation checkpoint is invalid JSON")
	}
	return nil
}

func (r *PostgresRepository) existingCreationAcceptance(ctx context.Context, querier taskRecordQuerier, workspaceID, userID, idempotencyKey, requestSHA256 string) (creationAcceptance, error) {
	job, err := scanCreationJob(querier.QueryRow(ctx, "SELECT "+creationJobColumns+` FROM task_creation_jobs
WHERE workspace_id=$1 AND created_by_user_id=$2 AND idempotency_key=$3`, workspaceID, userID, idempotencyKey))
	if err != nil {
		return creationAcceptance{}, err
	}
	if job.RequestSHA256 != requestSHA256 {
		return creationAcceptance{}, errCreationIdempotencyConflict
	}
	record, err := scanTaskRecord(querier.QueryRow(ctx, "SELECT "+taskRecordColumns+" FROM task_orchestration_records WHERE task_id=$1", job.TaskID))
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("load idempotent task creation record: %w", err)
	}
	return creationAcceptance{Record: record, Job: job}, nil
}

// AcceptCreation atomically persists the Task aggregate and its durable
// creation job. Reusing an idempotency key with the same request hash returns
// the original acceptance; reusing it for another intent fails closed.
func (r *PostgresRepository) AcceptCreation(ctx context.Context, request creationAcceptRequest) (creationAcceptance, error) {
	if r == nil || r.pool == nil {
		return creationAcceptance{}, errors.New("task creation PostgreSQL repository is unavailable")
	}
	if err := validateCreationAccept(request); err != nil {
		return creationAcceptance{}, err
	}
	checkpoint := request.InitialCheckpoint
	if len(checkpoint) == 0 {
		checkpoint = json.RawMessage(`{}`)
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("begin task creation acceptance: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, err := r.existingCreationAcceptance(ctx, tx, request.Record.WorkspaceID, request.Record.Request.CreatedByUserID, request.IdempotencyKey, request.RequestSHA256)
	if err == nil || errors.Is(err, errCreationIdempotencyConflict) {
		return existing, err
	}
	if !errors.Is(err, errCreationJobUnavailable) {
		return creationAcceptance{}, fmt.Errorf("look up task creation idempotency key: %w", err)
	}

	record := normalizePersistedRecord(request.Record)
	payload, err := taskRecordPayload(record)
	if err != nil {
		return creationAcceptance{}, err
	}
	saved, err := scanTaskRecord(tx.QueryRow(ctx, `INSERT INTO task_orchestration_records
(task_id,workspace_id,sandbox_id,revision,status,runtime_generation,active_execution_generation,payload)
VALUES ($1,$2,$3,1,$4,$5,$6,$7) RETURNING `+taskRecordColumns,
		record.TaskID, record.WorkspaceID, record.SandboxID, recordStatus(record), record.RuntimeGeneration, record.ActiveExecutionGeneration, payload))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return creationAcceptance{}, errRecordConflict
		}
		return creationAcceptance{}, fmt.Errorf("insert accepted task record: %w", err)
	}
	job, err := scanCreationJob(tx.QueryRow(ctx, `INSERT INTO task_creation_jobs
(run_id,task_id,workspace_id,created_by_user_id,idempotency_key,request_sha256,state,step,checkpoint)
VALUES ($1,$2,$3,$4,$5,$6,'queued',$7,$8) ON CONFLICT (workspace_id,created_by_user_id,idempotency_key) DO NOTHING
RETURNING `+creationJobColumns,
		request.RunID, record.TaskID, record.WorkspaceID, record.Request.CreatedByUserID, request.IdempotencyKey, request.RequestSHA256, request.InitialStep, checkpoint))
	if errors.Is(err, errCreationJobUnavailable) {
		// A concurrent transaction won the idempotency key. Its committed row is
		// visible to the following READ COMMITTED statement; this transaction's
		// Task insert is rolled back before returning the original acceptance.
		existing, lookupErr := r.existingCreationAcceptance(ctx, tx, record.WorkspaceID, record.Request.CreatedByUserID, request.IdempotencyKey, request.RequestSHA256)
		if lookupErr != nil {
			return creationAcceptance{}, lookupErr
		}
		return existing, nil
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return creationAcceptance{}, errRecordConflict
		}
		return creationAcceptance{}, fmt.Errorf("insert task creation job: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return creationAcceptance{}, creationCommitError(err)
	}
	return creationAcceptance{Record: saved, Job: job}, nil
}

func validLeaseTTL(ttl time.Duration) bool {
	return ttl >= time.Second && ttl <= time.Hour
}

// ClaimCreation obtains one ready or expired job without waiting behind jobs
// claimed by other workers. The random token is the fencing authority.
func (r *PostgresRepository) ClaimCreation(ctx context.Context, request creationClaimRequest) (creationLease, error) {
	if r == nil || r.pool == nil {
		return creationLease{}, errors.New("task creation PostgreSQL repository is unavailable")
	}
	if strings.TrimSpace(request.WorkerID) == "" || len(request.WorkerID) > 256 || !validLeaseTTL(request.LeaseTTL) {
		return creationLease{}, errors.New("task creation worker and lease TTL are invalid")
	}
	token := uuid.NewString()
	microseconds := request.LeaseTTL.Microseconds()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return creationLease{}, fmt.Errorf("begin task creation claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	job, err := scanCreationJob(tx.QueryRow(ctx, `WITH candidate AS (
    SELECT run_id FROM task_creation_jobs
    WHERE (state='queued' AND available_at <= clock_timestamp())
       OR (state='leased' AND lease_until <= clock_timestamp())
    ORDER BY available_at,accepted_at,run_id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE task_creation_jobs AS job SET
    state='leased',attempts=job.attempts+1,lease_owner=$1,lease_token=$2,
    lease_until=clock_timestamp()+($3::bigint * interval '1 microsecond'),updated_at=clock_timestamp()
FROM candidate WHERE job.run_id=candidate.run_id
RETURNING `+prefixedCreationJobColumns("job"), request.WorkerID, token, microseconds))
	if err != nil {
		if errors.Is(err, errCreationJobUnavailable) {
			return creationLease{}, errCreationJobUnavailable
		}
		return creationLease{}, fmt.Errorf("claim task creation job: %w", err)
	}
	record, err := scanTaskRecord(tx.QueryRow(ctx, "SELECT "+taskRecordColumns+" FROM task_orchestration_records WHERE task_id=$1", job.TaskID))
	if err != nil {
		return creationLease{}, fmt.Errorf("load claimed task creation record: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return creationLease{}, fmt.Errorf("commit task creation claim: %w", err)
	}
	return creationLease{Job: job, Record: record}, nil
}

func prefixedCreationJobColumns(alias string) string {
	parts := strings.Split(creationJobColumns, ",")
	for index := range parts {
		parts[index] = alias + "." + strings.TrimSpace(parts[index])
	}
	return strings.Join(parts, ",")
}

// RenewCreation extends a live lease. An expired token can never be revived.
func (r *PostgresRepository) RenewCreation(ctx context.Context, lease creationLease, ttl time.Duration) (creationLease, error) {
	if r == nil || r.pool == nil || lease.Job.RunID == "" || lease.Job.LeaseToken == "" || !validLeaseTTL(ttl) {
		return creationLease{}, errors.New("task creation lease renewal is invalid")
	}
	job, err := scanCreationJob(r.pool.QueryRow(ctx, `UPDATE task_creation_jobs SET
lease_until=clock_timestamp()+($3::bigint * interval '1 microsecond'),updated_at=clock_timestamp()
WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp()
RETURNING `+creationJobColumns, lease.Job.RunID, lease.Job.LeaseToken, ttl.Microseconds()))
	if errors.Is(err, errCreationJobUnavailable) {
		return creationLease{}, errCreationLeaseLost
	}
	if err != nil {
		return creationLease{}, fmt.Errorf("renew task creation lease: %w", err)
	}
	return creationLease{Job: job, Record: lease.Record}, nil
}

// RetryCreation atomically clears a terminal failure and makes the original
// job claimable again. Attempts remain cumulative for auditability.
func (r *PostgresRepository) RetryCreation(ctx context.Context, request creationRetryRequest) (creationAcceptance, error) {
	if r == nil || r.pool == nil || strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" {
		return creationAcceptance{}, errRecordNotFound
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("begin task creation retry: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	job, err := scanCreationJob(tx.QueryRow(ctx, "SELECT "+creationJobColumns+` FROM task_creation_jobs
WHERE task_id=$1 AND workspace_id=$2 FOR UPDATE`, request.TaskID, request.WorkspaceID))
	if errors.Is(err, errCreationJobUnavailable) {
		return creationAcceptance{}, errRecordNotFound
	}
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("lock failed task creation job: %w", err)
	}
	record, err := scanTaskRecord(tx.QueryRow(ctx, "SELECT "+taskRecordColumns+` FROM task_orchestration_records
WHERE task_id=$1 AND workspace_id=$2 FOR UPDATE`, request.TaskID, request.WorkspaceID))
	if errors.Is(err, errRecordNotFound) {
		return creationAcceptance{}, errRecordNotFound
	}
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("lock failed task creation record: %w", err)
	}
	if job.State != creationJobFailed || record.Creation.Status != CreationFailed {
		return creationAcceptance{}, errCreationNotRetryable
	}
	now := time.Now().UTC()
	record.Creation.Status = CreationQueued
	record.Creation.Failure = nil
	record.Creation.RetryAt = nil
	record.Creation.CompletedAt = nil
	record.Creation.UpdatedAt = now
	payload, err := taskRecordPayload(record)
	if err != nil {
		return creationAcceptance{}, err
	}
	saved, err := scanTaskRecord(tx.QueryRow(ctx, `UPDATE task_orchestration_records SET
revision=revision+1,payload=$3,updated_at=clock_timestamp()
WHERE task_id=$1 AND workspace_id=$2 AND revision=$4 RETURNING `+taskRecordColumns,
		record.TaskID, record.WorkspaceID, payload, record.Revision))
	if errors.Is(err, errRecordNotFound) {
		return creationAcceptance{}, errRecordConflict
	}
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("reset failed task creation record: %w", err)
	}
	job, err = scanCreationJob(tx.QueryRow(ctx, `UPDATE task_creation_jobs SET state='queued',available_at=clock_timestamp(),
lease_owner=NULL,lease_token=NULL,lease_until=NULL,failure_code='',failure_message='',completed_at=NULL,updated_at=clock_timestamp()
WHERE run_id=$1 AND state='failed' RETURNING `+creationJobColumns, job.RunID))
	if errors.Is(err, errCreationJobUnavailable) {
		return creationAcceptance{}, errCreationNotRetryable
	}
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("requeue failed task creation job: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return creationAcceptance{}, fmt.Errorf("commit task creation retry: %w", err)
	}
	return creationAcceptance{Record: saved, Job: job}, nil
}

// CancelCreation atomically fences a queued or failed creation job before the
// Task aggregate can be deleted. Locking the job first matches Claim/Retry and
// prevents a worker from acquiring the job between the delete preflight and
// record removal.
func (r *PostgresRepository) CancelCreation(ctx context.Context, request creationCancelRequest) (creationAcceptance, error) {
	if r == nil || r.pool == nil || strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" {
		return creationAcceptance{}, errRecordNotFound
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("begin task creation cancellation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	job, err := scanCreationJob(tx.QueryRow(ctx, "SELECT "+creationJobColumns+` FROM task_creation_jobs
WHERE task_id=$1 AND workspace_id=$2 FOR UPDATE`, request.TaskID, request.WorkspaceID))
	if errors.Is(err, errCreationJobUnavailable) {
		return creationAcceptance{}, errCreationJobUnavailable
	}
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("lock task creation job for cancellation: %w", err)
	}
	record, err := scanTaskRecord(tx.QueryRow(ctx, "SELECT "+taskRecordColumns+` FROM task_orchestration_records
WHERE task_id=$1 AND workspace_id=$2 FOR UPDATE`, request.TaskID, request.WorkspaceID))
	if errors.Is(err, errRecordNotFound) {
		return creationAcceptance{}, errRecordNotFound
	}
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("lock task creation record for cancellation: %w", err)
	}

	switch job.State {
	case creationJobLeased:
		return creationAcceptance{}, errCreationRunning
	case creationJobSucceeded:
		return creationAcceptance{}, errCreationNotRetryable
	case creationJobCanceled:
		if err = tx.Commit(ctx); err != nil {
			return creationAcceptance{}, fmt.Errorf("commit idempotent task creation cancellation: %w", err)
		}
		return creationAcceptance{Record: record, Job: job}, nil
	case creationJobQueued, creationJobFailed:
	default:
		return creationAcceptance{}, errCreationNotRetryable
	}

	job, err = scanCreationJob(tx.QueryRow(ctx, `UPDATE task_creation_jobs SET
state='canceled',lease_owner=NULL,lease_token=NULL,lease_until=NULL,
completed_at=COALESCE(completed_at,clock_timestamp()),updated_at=clock_timestamp()
WHERE run_id=$1 AND state IN ('queued','failed')
RETURNING `+creationJobColumns, job.RunID))
	if errors.Is(err, errCreationJobUnavailable) {
		return creationAcceptance{}, errCreationRunning
	}
	if err != nil {
		return creationAcceptance{}, fmt.Errorf("cancel task creation job: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return creationAcceptance{}, fmt.Errorf("commit task creation cancellation: %w", err)
	}
	return creationAcceptance{Record: record, Job: job}, nil
}

func validateCreationUpdate(update creationUpdate) (json.RawMessage, error) {
	if strings.TrimSpace(update.Step) == "" || len(update.Step) > 128 || len(update.Checkpoint) > 1<<20 || update.Record == nil || update.ExpectedRevision == 0 {
		return nil, errInvalidCreationTransition
	}
	if update.Record.Revision != update.ExpectedRevision {
		return nil, errRecordConflict
	}
	checkpoint := update.Checkpoint
	if len(checkpoint) == 0 {
		checkpoint = json.RawMessage(`{}`)
	}
	if !json.Valid(checkpoint) || len(update.FailureCode) > 128 || len(update.FailureMessage) > 4096 {
		return nil, errInvalidCreationTransition
	}
	switch update.Disposition {
	case creationCheckpoint, creationComplete:
		if !update.RetryAt.IsZero() || update.FailureCode != "" || update.FailureMessage != "" {
			return nil, errInvalidCreationTransition
		}
	case creationRetry:
		if update.RetryAt.IsZero() || strings.TrimSpace(update.FailureCode) == "" {
			return nil, errInvalidCreationTransition
		}
	case creationFail:
		if strings.TrimSpace(update.FailureCode) == "" || !update.RetryAt.IsZero() {
			return nil, errInvalidCreationTransition
		}
	default:
		return nil, errInvalidCreationTransition
	}
	return checkpoint, nil
}

// ApplyCreation is the single fenced state-transition operation. It covers a
// non-terminal checkpoint, successful completion, retry scheduling and
// permanent failure without widening the persistence interface per step.
func (r *PostgresRepository) ApplyCreation(ctx context.Context, lease creationLease, update creationUpdate) (creationApplyResult, error) {
	if r == nil || r.pool == nil || lease.Job.RunID == "" || lease.Job.LeaseToken == "" {
		return creationApplyResult{}, errors.New("task creation lease is invalid")
	}
	checkpoint, err := validateCreationUpdate(update)
	if err != nil {
		return creationApplyResult{}, err
	}
	if update.Record.TaskID != lease.Job.TaskID || update.Record.WorkspaceID != lease.Job.WorkspaceID {
		return creationApplyResult{}, errInvalidCreationTransition
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return creationApplyResult{}, fmt.Errorf("begin task creation transition: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	locked, err := scanCreationJob(tx.QueryRow(ctx, "SELECT "+creationJobColumns+` FROM task_creation_jobs
WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp()
FOR UPDATE`, lease.Job.RunID, lease.Job.LeaseToken))
	if errors.Is(err, errCreationJobUnavailable) {
		return creationApplyResult{}, errCreationLeaseLost
	}
	if err != nil {
		return creationApplyResult{}, fmt.Errorf("lock task creation lease: %w", err)
	}
	if locked.TaskID != update.Record.TaskID || locked.WorkspaceID != update.Record.WorkspaceID {
		return creationApplyResult{}, errInvalidCreationTransition
	}
	record := normalizePersistedRecord(*update.Record)
	payload, err := taskRecordPayload(record)
	if err != nil {
		return creationApplyResult{}, err
	}
	savedRecord, err := scanTaskRecord(tx.QueryRow(ctx, `UPDATE task_orchestration_records SET
workspace_id=$2,sandbox_id=$3,revision=revision+1,status=$4,runtime_generation=$5,active_execution_generation=$6,payload=$7,updated_at=clock_timestamp()
WHERE task_id=$1 AND revision=$8 RETURNING `+taskRecordColumns,
		record.TaskID, record.WorkspaceID, record.SandboxID, recordStatus(record), record.RuntimeGeneration, record.ActiveExecutionGeneration, payload, update.ExpectedRevision))
	if errors.Is(err, errRecordNotFound) {
		return creationApplyResult{}, errRecordConflict
	}
	if err != nil {
		return creationApplyResult{}, fmt.Errorf("save task creation aggregate: %w", err)
	}
	var query string
	args := []any{lease.Job.RunID, lease.Job.LeaseToken, update.Step, checkpoint}
	switch update.Disposition {
	case creationCheckpoint:
		query = `UPDATE task_creation_jobs SET step=$3,checkpoint=$4,updated_at=clock_timestamp()
WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp()
RETURNING ` + creationJobColumns
	case creationComplete:
		query = `UPDATE task_creation_jobs SET state='succeeded',step=$3,checkpoint=$4,
lease_owner=NULL,lease_token=NULL,lease_until=NULL,failure_code='',failure_message='',completed_at=clock_timestamp(),updated_at=clock_timestamp()
WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp()
RETURNING ` + creationJobColumns
	case creationRetry:
		args = append(args, update.RetryAt, update.FailureCode, update.FailureMessage)
		query = `UPDATE task_creation_jobs SET state='queued',step=$3,checkpoint=$4,available_at=$5,
lease_owner=NULL,lease_token=NULL,lease_until=NULL,failure_code=$6,failure_message=$7,updated_at=clock_timestamp()
WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp()
RETURNING ` + creationJobColumns
	case creationFail:
		args = append(args, update.FailureCode, update.FailureMessage)
		query = `UPDATE task_creation_jobs SET state='failed',step=$3,checkpoint=$4,
lease_owner=NULL,lease_token=NULL,lease_until=NULL,failure_code=$5,failure_message=$6,completed_at=clock_timestamp(),updated_at=clock_timestamp()
WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp()
RETURNING ` + creationJobColumns
	}
	job, err := scanCreationJob(tx.QueryRow(ctx, query, args...))
	if errors.Is(err, errCreationJobUnavailable) {
		return creationApplyResult{}, errCreationLeaseLost
	}
	if err != nil {
		return creationApplyResult{}, fmt.Errorf("apply task creation transition: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return creationApplyResult{}, fmt.Errorf("commit task creation transition: %w", err)
	}
	return creationApplyResult{Record: savedRecord, Job: job}, nil
}

var _ recordRepository = (*PostgresRepository)(nil)
var _ creationRepository = (*PostgresRepository)(nil)
