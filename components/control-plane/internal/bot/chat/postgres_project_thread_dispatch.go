package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) CreateDispatch(ctx context.Context, v dispatchRecord) (dispatchRecord, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return v, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if existing, found, err := prepareDispatchCreation(ctx, tx, v); err != nil || found {
		return existing, err
	}
	key := dispatchWorkKey(v.Operation)
	if err = validateNewDispatch(ctx, tx, key, v.Operation); err != nil {
		return v, err
	}
	if err = insertProjectDispatch(ctx, tx, v, key); err != nil {
		return v, err
	}
	return v, tx.Commit(ctx)
}

func prepareDispatchCreation(ctx context.Context, tx pgx.Tx, v dispatchRecord) (dispatchRecord, bool, error) {
	if err := lockDispatchProject(ctx, tx, v.Operation); err != nil {
		return v, false, err
	}
	if err := guardLegacyDispatchAuthority(ctx, tx, v.Operation); err != nil {
		return v, false, err
	}
	old, err := readDispatch(ctx, tx, v.Operation.ID, false)
	if err == nil {
		if old.InputSHA256 != v.InputSHA256 {
			return old, false, ErrIdempotencyConflict
		}
		return old, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return v, false, err
	}
	return v, false, nil
}

func validateNewDispatch(ctx context.Context, tx pgx.Tx, key string, op ProjectThreadDispatchOperation) error {
	if err := checkPreviousDispatch(ctx, tx, key, op); err != nil {
		return err
	}
	current, err := readCurrentDispatchGraph(ctx, tx, op)
	if err != nil {
		return err
	}
	return validateDispatchDependencies(op, current)
}

// insertProjectDispatch 在 createDispatch 持有的作用域锁和事务内写入意图、当前版本与观察目标。
func insertProjectDispatch(ctx context.Context, tx pgx.Tx, v dispatchRecord, key string) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workspace_agent_project_dispatches(id,work_key,request_sha256,revision,document,phase,available_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, v.Operation.ID, key, v.Operation.RequestSHA256, v.Operation.Revision, data, v.Operation.Phase, v.AvailableAt)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workspace_agent_project_work_items(work_key,operation_id) VALUES($1,$2) ON CONFLICT(work_key) DO UPDATE SET operation_id=EXCLUDED.operation_id`, key, v.Operation.ID)
	if err != nil {
		return err
	}
	return registerDispatchWorkbench(ctx, tx, v)
}

func readCurrentDispatchGraph(ctx context.Context, tx pgx.Tx, o ProjectThreadDispatchOperation) (map[string]dispatchRecord, error) {
	rows, err := tx.Query(ctx, `SELECT d.document FROM workspace_agent_project_work_items AS w JOIN workspace_agent_project_dispatches AS d ON d.id=w.operation_id WHERE d.document->'operation'->>'organizationId'=$1 AND d.document->'operation'->>'userId'=$2 AND d.document->'operation'->>'workspaceId'=$3 AND d.document->'operation'->>'projectId'=$4 AND d.document->'operation'->>'parentConversationId'=$5`, o.OrganizationID, o.UserID, o.WorkspaceID, o.ProjectID, o.ParentConversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	current := map[string]dispatchRecord{}
	for rows.Next() {
		var data []byte
		var record dispatchRecord
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &record); err != nil {
			return nil, err
		}
		current[record.Operation.WorkItemID] = record
	}
	return current, rows.Err()
}

type dispatchQuery interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readDispatch(ctx context.Context, q dispatchQuery, id string, locked bool) (dispatchRecord, error) {
	var v dispatchRecord
	var data []byte
	var lease *time.Time
	sql := `SELECT document,fence,lease_until,available_at FROM workspace_agent_project_dispatches WHERE id=$1`
	if locked {
		sql += " FOR UPDATE"
	}
	err := q.QueryRow(ctx, sql, id).Scan(&data, &v.Fence, &lease, &v.AvailableAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, err
	}
	fence, available := v.Fence, v.AvailableAt
	err = json.Unmarshal(data, &v)
	v.Fence = fence
	v.AvailableAt = available
	v.LeaseUntil = time.Time{}
	if lease != nil {
		v.LeaseUntil = *lease
	}
	return v, err
}
func (r *PostgresRepository) GetDispatch(ctx context.Context, id string) (dispatchRecord, error) {
	return readDispatch(ctx, r.pool, id, false)
}
func (r *PostgresRepository) ClaimDispatch(ctx context.Context, now time.Time, ttl time.Duration) (dispatchRecord, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return dispatchRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('project-dispatch-fairness',0))`); err != nil {
		return dispatchRecord{}, err
	}
	var id, scope string
	err = tx.QueryRow(ctx, `SELECT d.id, jsonb_build_array(d.document->'operation'->>'organizationId',d.document->'operation'->>'userId',d.document->'operation'->>'workspaceId',d.document->'operation'->>'projectId')::text AS scope
FROM workspace_agent_project_dispatches AS d
LEFT JOIN workspace_agent_project_dispatch_fairness AS f ON f.scope=jsonb_build_array(d.document->'operation'->>'organizationId',d.document->'operation'->>'userId',d.document->'operation'->>'workspaceId',d.document->'operation'->>'projectId')
WHERE d.phase NOT IN ('awaiting_approval','settled','cancelled','rejected','planned') AND d.available_at <= $1 AND (d.lease_until IS NULL OR d.lease_until <= $1)
ORDER BY COALESCE(f.last_served_at,'epoch'::timestamptz),
 LEAST(1000000, COALESCE((d.document->'operation'->>'priority')::int,0) + GREATEST(0,FLOOR(EXTRACT(EPOCH FROM ($1 - d.available_at)))::int)) DESC,
 d.available_at,d.id FOR UPDATE OF d SKIP LOCKED LIMIT 1`, now).Scan(&id, &scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return dispatchRecord{}, ErrNotFound
	}
	if err != nil {
		return dispatchRecord{}, err
	}
	v, err := readDispatch(ctx, tx, id, false)
	if err != nil {
		return v, err
	}
	v.Fence++
	v.LeaseUntil = now.Add(ttl)
	_, err = tx.Exec(ctx, `UPDATE workspace_agent_project_dispatches SET fence=$2,lease_until=$3 WHERE id=$1`, id, v.Fence, v.LeaseUntil)
	if err != nil {
		return v, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_agent_project_dispatch_fairness(scope,last_served_at) VALUES($1::jsonb,$2) ON CONFLICT(scope) DO UPDATE SET last_served_at=EXCLUDED.last_served_at`, scope, now); err != nil {
		return v, err
	}
	return v, tx.Commit(ctx)
}
func (r *PostgresRepository) SaveDispatch(ctx context.Context, v dispatchRecord, revision, fence uint64, release bool) (dispatchRecord, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return v, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = checkProjectWriteTx(ctx, tx, projectScope(v.Operation.UserID, v.Operation.WorkspaceID, v.Operation.ProjectID)); err != nil {
		return v, err
	}
	previous, err := readDispatch(ctx, tx, v.Operation.ID, false)
	if err != nil {
		return v, err
	}
	dispatchSaveRevision(&v, previous, revision, fence)
	if release {
		v.LeaseUntil = time.Time{}
	}
	data, err := json.Marshal(v)
	if err != nil {
		return v, err
	}
	var lease *time.Time
	if !v.LeaseUntil.IsZero() {
		lease = &v.LeaseUntil
	}
	result, err := tx.Exec(ctx, `UPDATE workspace_agent_project_dispatches SET document=$2,revision=$3,phase=$4,lease_until=$5,available_at=$6,fence=CASE WHEN $8=0 THEN fence+1 ELSE fence END WHERE id=$1 AND revision=$7 AND ($8=0 OR (fence=$8 AND lease_until>clock_timestamp()))`, v.Operation.ID, data, v.Operation.Revision, v.Operation.Phase, lease, v.AvailableAt, revision, fence)
	if err != nil {
		return v, err
	}
	if result.RowsAffected() != 1 {
		return v, ErrLeaseLost
	}
	return v, tx.Commit(ctx)
}

func (r *PostgresRepository) ListDispatches(ctx context.Context, user, workspace, project, parent string) ([]dispatchRecord, error) {
	rows, err := r.pool.Query(ctx, `SELECT document FROM workspace_agent_project_dispatches WHERE document->'operation'->>'userId'=$1 AND document->'operation'->>'workspaceId'=$2 AND document->'operation'->>'projectId'=$3 AND document->'operation'->>'parentConversationId'=$4 ORDER BY available_at,id`, user, workspace, project, parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []dispatchRecord{}
	for rows.Next() {
		var data []byte
		var v dispatchRecord
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &v); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func checkPreviousDispatch(ctx context.Context, tx pgx.Tx, key string, next ProjectThreadDispatchOperation) error {
	var current string
	err := tx.QueryRow(ctx, `SELECT operation_id FROM workspace_agent_project_work_items WHERE work_key=$1 FOR UPDATE`, key).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		if next.ExpectedRevision != 0 {
			return ErrConflict
		}
		return nil
	}
	if err != nil {
		return err
	}
	previous, err := readDispatch(ctx, tx, current, false)
	if err != nil {
		return err
	}
	return validNextDispatch(previous.Operation, next)
}
func validNextDispatch(old, next ProjectThreadDispatchOperation) error {
	if old.ThreadID != next.ThreadID || old.OperationRevision >= next.OperationRevision || old.Revision != next.ExpectedRevision {
		return ErrConflict
	}
	// 只允许明确复用同一 Thread 的后续意图排队；实际换代必须等所有前序操作结束。
	if !dispatchTerminal(old.Phase) && (next.ExistingThreadID == "" || next.ExistingThreadID != old.ThreadID) {
		return ErrConflict
	}
	return nil
}

func lockDispatchProject(ctx context.Context, tx pgx.Tx, o ProjectThreadDispatchOperation) error {
	if err := checkProjectWriteTx(ctx, tx, projectScope(o.UserID, o.WorkspaceID, o.ProjectID)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "project-dispatch-scope:"+dispatchScopeKey(o))
	return err
}
