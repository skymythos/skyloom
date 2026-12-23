package observabilityrun

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func (r *PostgresRepository) Query(ctx context.Context, query Query, visit func(Run) error) (int, error) {
	clauses := []string{"workspace_id=$1", "started_at >= $2", "started_at < $3"}
	args := []any{query.WorkspaceID, query.From.UTC(), query.To.UTC()}
	add := func(clause string, value any) {
		args = append(args, value)
		clauses = append(clauses, fmt.Sprintf(clause, len(args)))
	}
	if !query.AsOf.IsZero() {
		add("(index_expires_at > $%d OR payload ? 'purgedAt')", query.AsOf.UTC())
	}
	if query.SessionOnly {
		add("(payload->>'workloadKind' IN ('assistant','development_machine') AND payload->>'ownerUserId'=$%d)", query.OwnerUserID)
	} else if query.OwnerUserID != "" {
		add("(payload->>'workloadKind' <> 'development_machine' OR payload->>'ownerUserId'=$%d)", query.OwnerUserID)
	}
	if query.ExcludePersonal {
		clauses = append(clauses, "COALESCE(payload->>'workloadKind', '') <> '' AND payload->>'workloadKind' <> 'development_machine'")
	}
	if query.ProjectID != "" {
		add("(payload->>'projectId'=$%d OR (COALESCE(payload->>'projectId', '') = '' AND EXISTS (SELECT 1 FROM task_orchestration_records t WHERE t.workspace_id=observability_runs.workspace_id AND t.task_id=observability_runs.task_id AND t.payload->'request'->>'projectId'=$%[1]d)))", query.ProjectID)
	}
	if query.WorkloadKind != "" {
		add("payload->>'workloadKind'=$%d", query.WorkloadKind)
	}
	if query.WorkloadID != "" {
		add("payload->>'workloadId'=$%d", query.WorkloadID)
	}
	if query.ModelID != "" {
		add("payload->>'modelId'=$%d", query.ModelID)
	}
	if query.Status != "" {
		add("payload->>'status'=$%d", query.Status)
	}
	if query.Search != "" {
		add("strpos(lower(concat_ws(' ', payload->>'title', payload->>'runId', payload->>'taskId', payload->>'modelId', payload->>'traceId')), lower($%d)) > 0", query.Search)
	}
	if query.TraceID != "" {
		add("payload->>'traceId'=$%d", query.TraceID)
	}
	where := strings.Join(clauses, " AND ")
	var total int
	if err := r.pool.QueryRow(ctx, "SELECT count(*) FROM observability_runs WHERE "+where, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count observability runs: %w", err)
	}
	sql := "SELECT payload FROM observability_runs WHERE " + where + " ORDER BY started_at DESC, run_id DESC"
	if query.Limit > 0 {
		args = append(args, query.Limit)
		sql += fmt.Sprintf(" LIMIT $%d", len(args))
		args = append(args, query.Offset)
		sql += fmt.Sprintf(" OFFSET $%d", len(args))
	}
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return 0, fmt.Errorf("query observability runs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return 0, err
		}
		var run Run
		if err := json.Unmarshal(payload, &run); err != nil {
			return 0, err
		}
		if err := visit(run); err != nil {
			return 0, err
		}
	}
	return total, rows.Err()
}

//go:embed migrations/001_observability_runs.sql
var migration string

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("observability run PostgreSQL pool is required")
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if _, err := r.pool.Exec(ctx, migration); err != nil {
		return fmt.Errorf("migrate observability runs: %w", err)
	}
	return nil
}

func (r *PostgresRepository) Upsert(ctx context.Context, run Run) (Run, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Run{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockRun(ctx, tx, run.RunID); err != nil {
		return Run{}, err
	}
	current, err := scanRun(tx.QueryRow(ctx, "SELECT payload FROM observability_runs WHERE run_id=$1 FOR UPDATE", run.RunID))
	if err != nil && !errors.Is(err, ErrRunNotFound) {
		return Run{}, err
	}
	if err == nil {
		run = preserveSourceFields(current, run)
		run = preserveExecutionLifecycle(current, run)
		run.PendingFacts = current.PendingFacts
	}
	if err = writeRun(ctx, tx, run); err != nil {
		return Run{}, err
	}
	return run, tx.Commit(ctx)
}

func (r *PostgresRepository) ApplySourceSnapshot(ctx context.Context, run Run) (Run, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Run{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockRun(ctx, tx, run.RunID); err != nil {
		return Run{}, err
	}
	current, err := scanRun(tx.QueryRow(ctx, "SELECT payload FROM observability_runs WHERE run_id=$1 OR task_id=$2 FOR UPDATE", run.RunID, run.TaskID))
	if err != nil && !errors.Is(err, ErrRunNotFound) {
		return Run{}, err
	}
	if err == nil {
		var next Run
		next, err = applySource(current, run)
		if err != nil {
			return Run{}, err
		}
		if next.SourceRevision == current.SourceRevision {
			return current, tx.Commit(ctx)
		}
		run = next
	}
	if err = writeRun(ctx, tx, run); err != nil {
		return Run{}, err
	}
	return run, tx.Commit(ctx)
}

func lockRun(ctx context.Context, tx pgx.Tx, runID string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", runID)
	return err
}

var statisticFields = []string{"durationMillis", "turns", "toolCalls", "inputTokens", "outputTokens", "unclassifiedTokens", "reasoningTokens", "cacheReadTokens", "cacheWriteTokens", "aggregateVersion", "estimatedCostUsd", "usageKnown", "costKnown"}

func writeRun(ctx context.Context, tx pgx.Tx, run Run) error {
	payload, err := json.Marshal(run)
	if err != nil {
		return err
	}
	var metadata map[string]json.RawMessage
	if err = json.Unmarshal(payload, &metadata); err != nil {
		return err
	}
	for _, key := range statisticFields {
		delete(metadata, key)
	}
	payload, err = json.Marshal(metadata)
	if err != nil {
		return err
	}
	// 旧统计由迁移确认后删除；普通元数据更新不能提前丢弃尚未上报的证据。
	_, err = tx.Exec(ctx, `INSERT INTO observability_runs (run_id,task_id,workspace_id,started_at,index_expires_at,payload)
VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (run_id) DO UPDATE SET
task_id=EXCLUDED.task_id,workspace_id=EXCLUDED.workspace_id,started_at=EXCLUDED.started_at,index_expires_at=EXCLUDED.index_expires_at,payload=EXCLUDED.payload || COALESCE((SELECT jsonb_object_agg(key,value) FROM jsonb_each(observability_runs.payload) WHERE key=ANY($7::text[])),'{}'::jsonb),updated_at=now()`,
		run.RunID, run.TaskID, run.WorkspaceID, run.StartedAt, run.IndexExpiresAt, payload, statisticFields)
	if err != nil {
		return fmt.Errorf("upsert observability run: %w", err)
	}
	return nil
}

func scanRun(row pgx.Row) (Run, error) {
	var payload []byte
	if err := row.Scan(&payload); errors.Is(err, pgx.ErrNoRows) {
		return Run{}, ErrRunNotFound
	} else if err != nil {
		return Run{}, err
	}
	var run Run
	if err := json.Unmarshal(payload, &run); err != nil {
		return Run{}, fmt.Errorf("decode observability run: %w", err)
	}
	return run, nil
}

func (r *PostgresRepository) Get(ctx context.Context, runID string) (Run, error) {
	return scanRun(r.pool.QueryRow(ctx, "SELECT payload FROM observability_runs WHERE run_id=$1", runID))
}

func (r *PostgresRepository) GetByTask(ctx context.Context, taskID string) (Run, error) {
	return scanRun(r.pool.QueryRow(ctx, "SELECT payload FROM observability_runs WHERE task_id=$1", taskID))
}

func (r *PostgresRepository) List(ctx context.Context, workspaceID string) ([]Run, error) {
	rows, err := r.pool.Query(ctx, "SELECT payload FROM observability_runs WHERE workspace_id=$1 ORDER BY started_at DESC", workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list observability runs: %w", err)
	}
	defer rows.Close()
	values := []Run{}
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		var run Run
		if err := json.Unmarshal(payload, &run); err != nil {
			return nil, err
		}
		values = append(values, run)
	}
	return values, rows.Err()
}
