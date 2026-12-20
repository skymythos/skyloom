package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// registerDispatchWorkbench 与意图同事务登记观察目标；后台不依赖页面打开。
func registerDispatchWorkbench(ctx context.Context, tx pgx.Tx, v dispatchRecord) error {
	o := v.Operation
	q := ProjectWorkbenchRequest{WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ParentConversationID: o.ParentConversationID}
	t := makeWorkbenchTarget(o.UserID, o.OrganizationID, q, v.MachineID, v.EnvironmentGeneration, v.Target)
	return registerWorkbenchTarget(ctx, tx, t)
}

func registerWorkbenchTarget(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, t workbenchTarget) error {
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `INSERT INTO workspace_agent_project_workbenches(id,target) VALUES($1,$2)
	ON CONFLICT(id) DO UPDATE SET target=EXCLUDED.target,
	version=workspace_agent_project_workbenches.version+CASE WHEN workspace_agent_project_workbenches.target<>EXCLUDED.target THEN 1 ELSE 0 END,
	refreshed_at=CASE WHEN workspace_agent_project_workbenches.target<>EXCLUDED.target THEN 'epoch'::timestamptz ELSE workspace_agent_project_workbenches.refreshed_at END
	WHERE (workspace_agent_project_workbenches.target->'Scope'->>'runtimeGeneration')::numeric <= (EXCLUDED.target->'Scope'->>'runtimeGeneration')::numeric`, t.ID, data)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return err
}

func (r *PostgresRepository) RegisterWorkbench(ctx context.Context, t workbenchTarget) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = checkProjectWriteTx(ctx, tx, projectScope(t.UserID, t.Scope.WorkspaceID, t.Scope.ProjectID)); err != nil {
		return err
	}
	if err = registerWorkbenchTarget(ctx, tx, t); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) NextWorkbench(ctx context.Context) (workbenchTarget, error) {
	var t workbenchTarget
	var data []byte
	err := r.pool.QueryRow(ctx, `UPDATE workspace_agent_project_workbenches SET refreshed_at=now()
	WHERE id=(SELECT id FROM workspace_agent_project_workbenches ORDER BY refreshed_at,id FOR UPDATE SKIP LOCKED LIMIT 1)
	RETURNING target`).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	if err == nil {
		err = json.Unmarshal(data, &t)
	}
	return t, err
}

func (r *PostgresRepository) ClaimWorkbench(ctx context.Context) (workbenchRecord, error) {
	var record workbenchRecord
	var source uint64
	var snapshot, target []byte
	err := r.pool.QueryRow(ctx, `UPDATE workspace_agent_project_workbenches SET refreshed_at=clock_timestamp()+interval '20 seconds'
	WHERE id=(SELECT id FROM workspace_agent_project_workbenches
		WHERE refreshed_at<=statement_timestamp()-interval '1 second'
		ORDER BY refreshed_at,id FOR UPDATE SKIP LOCKED LIMIT 1)
	RETURNING id,version,signature,source_cursor,dispatch_cursor,retained_after,snapshot,target,refreshed_at`).Scan(
		&record.Target.ID, &record.Version, &record.Signature, &source, &record.DispatchCursor, &record.RetainedAfter, &snapshot, &target, &record.refreshedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return record, ErrNotFound
	}
	if err != nil {
		return record, err
	}
	record.claimed = true
	err = decodeWorkbenchRecord(&record, source, snapshot, target)
	return record, err
}

func (r *PostgresRepository) ReleaseWorkbench(ctx context.Context, id string, until time.Time) error {
	_, err := r.pool.Exec(ctx, `UPDATE workspace_agent_project_workbenches SET refreshed_at=clock_timestamp()
	WHERE id=$1 AND refreshed_at=$2 AND refreshed_at>clock_timestamp()`, id, until)
	return err
}

func (r *PostgresRepository) ReadWorkbench(ctx context.Context, t workbenchTarget, after uint64, limit int) (workbenchRecord, api.ProjectWorkbenchEvents, error) {
	var record workbenchRecord
	var result api.ProjectWorkbenchEvents
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return record, result, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	record, err = readWorkbenchRecord(ctx, tx, t, false)
	if err != nil {
		return record, result, err
	}
	result = api.ProjectWorkbenchEvents{SchemaVersion: 1, Scope: record.Snapshot.Scope, Events: []api.ProjectWorkbenchEvent{}, NextCursor: after, Watermark: record.Snapshot.Watermark}
	if workbenchResetRequired(record, t, after) {
		result.ResetRequired = true
		return record, result, tx.Commit(ctx)
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	if err = readWorkbenchEventPage(ctx, tx, t.ID, after, limit, &result); err != nil {
		return record, result, err
	}
	if result.NextCursor == result.Watermark {
		latest := record.Snapshot
		result.Snapshot = &latest
	}
	return record, result, tx.Commit(ctx)
}
func workbenchResetRequired(record workbenchRecord, t workbenchTarget, after uint64) bool {
	return (record.RetainedAfter > 0 && after <= record.RetainedAfter) || after > record.Snapshot.Watermark || record.Snapshot.Scope.Key != t.Scope.Key
}
func readWorkbenchEventPage(ctx context.Context, tx pgx.Tx, id string, after uint64, limit int, result *api.ProjectWorkbenchEvents) error {
	rows, err := tx.Query(ctx, `SELECT document FROM workspace_agent_project_workbench_events WHERE scope_id=$1 AND sequence>$2 ORDER BY sequence LIMIT $3`, id, after, limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var event api.ProjectWorkbenchEvent
		if err = rows.Scan(&raw); err == nil {
			err = json.Unmarshal(raw, &event)
		}
		if err != nil {
			return err
		}
		result.Events = append(result.Events, event)
		result.NextCursor = event.ProjectSequence
	}
	return rows.Err()
}

func readWorkbenchRecord(ctx context.Context, q dispatchQuery, t workbenchTarget, locked bool) (workbenchRecord, error) {
	v := workbenchRecord{Target: t}
	var data, target []byte
	sql := `SELECT version,signature,source_cursor,dispatch_cursor,retained_after,snapshot,target,refreshed_at FROM workspace_agent_project_workbenches WHERE id=$1`
	if locked {
		sql += " FOR UPDATE"
	}
	var source uint64
	err := q.QueryRow(ctx, sql, t.ID).Scan(&v.Version, &v.Signature, &source, &v.DispatchCursor, &v.RetainedAfter, &data, &target, &v.refreshedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, err
	}
	if err = decodeWorkbenchRecord(&v, source, data, target); err != nil {
		return v, err
	}
	if v.Snapshot.SchemaVersion == 0 {
		v.Snapshot.Scope = t.Scope
	}
	return v, nil
}

func decodeWorkbenchRecord(v *workbenchRecord, source uint64, data, target []byte) error {
	var stored workbenchTarget
	if err := json.Unmarshal(target, &stored); err != nil {
		return err
	}
	if stored.ID != v.Target.ID {
		return ErrInvalid
	}
	v.Target = stored
	if len(data) > 0 {
		if err := json.Unmarshal(data, &v.Snapshot); err != nil {
			return err
		}
	}
	if v.Snapshot.SchemaVersion == 0 {
		v.Snapshot.Scope = stored.Scope
	} else if v.Snapshot.SourceCursor != source {
		return ErrInvalid
	}
	return nil
}

func (r *PostgresRepository) WorkbenchDispatchEvents(ctx context.Context, t workbenchTarget, after uint64) ([]api.ProjectSourceEvent, uint64, error) {
	key, err := json.Marshal([]string{t.OrganizationID, t.UserID, t.Scope.WorkspaceID, t.Scope.ProjectID, t.Scope.ParentConversationID})
	if err != nil {
		return nil, after, err
	}
	rows, err := r.pool.Query(ctx, `SELECT sequence,document FROM workspace_agent_project_dispatch_events WHERE scope=$1::jsonb AND sequence>$2 ORDER BY sequence LIMIT 256`, string(key), after)
	if err != nil {
		return nil, after, err
	}
	defer rows.Close()
	items := []api.ProjectSourceEvent{}
	for rows.Next() {
		var raw []byte
		var event api.ProjectSourceEvent
		if err = rows.Scan(&after, &raw); err != nil {
			return nil, after, err
		}
		if err = json.Unmarshal(raw, &event); err != nil {
			return nil, after, err
		}
		items = append(items, event)
	}
	return items, after, rows.Err()
}

func (r *PostgresRepository) WorkbenchCycleEvents(ctx context.Context, t workbenchTarget) ([]workbenchCycleEvent, error) {
	key, err := json.Marshal([]string{t.OrganizationID, t.UserID, t.Scope.WorkspaceID, t.Scope.ProjectID, t.Scope.ParentConversationID})
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `SELECT operation_id,revision,document FROM workspace_agent_project_dispatch_events
		WHERE scope=$1::jsonb UNION ALL SELECT document->>'dispatchId',(document->>'dispatchRevision')::bigint,document FROM workspace_agent_project_workbench_events WHERE scope_id=$2 AND COALESCE(document->>'dispatchId','')<>'' AND COALESCE((document->>'dispatchRevision')::bigint,0)>0 ORDER BY operation_id,revision`, string(key), t.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []workbenchCycleEvent{}
	for rows.Next() {
		var value workbenchCycleEvent
		var raw []byte
		if err = rows.Scan(&value.OperationID, &value.Revision, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &value.Source); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) MarkWorkbenchStale(ctx context.Context, record workbenchRecord, reason string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE workspace_agent_project_workbenches SET refreshed_at=GREATEST(refreshed_at,clock_timestamp()),
	snapshot=CASE WHEN snapshot IS NULL THEN NULL ELSE jsonb_set(jsonb_set(snapshot,'{stale}','true'),'{staleReason}',to_jsonb($2::text)) END
	WHERE id=$1 AND version=$3 AND target->'Scope'->>'key'=$4
	AND ($5::timestamptz IS NULL OR (refreshed_at=$5 AND refreshed_at>clock_timestamp()))`, record.Target.ID, reason, record.Version, record.Target.Scope.Key, record.claimExpiry())
	if err == nil && record.claimed && tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return err
}
