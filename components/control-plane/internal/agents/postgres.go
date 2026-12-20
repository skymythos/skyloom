package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ Pool *pgxpool.Pool }

func (s PostgresStore) Migrate(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS cowork_dag_definitions(workspace_id text NOT NULL,id text NOT NULL,revision bigint NOT NULL,body jsonb NOT NULL,PRIMARY KEY(workspace_id,id));
 ALTER TABLE cowork_dag_definitions ADD COLUMN IF NOT EXISTS paused boolean NOT NULL DEFAULT false,ADD COLUMN IF NOT EXISTS deleted_at timestamptz;
 CREATE TABLE IF NOT EXISTS cowork_dag_revisions(workspace_id text NOT NULL,definition_id text NOT NULL,revision bigint NOT NULL,digest text NOT NULL,body jsonb NOT NULL,PRIMARY KEY(workspace_id,definition_id,revision));
 CREATE TABLE IF NOT EXISTS cowork_dag_runs(workspace_id text NOT NULL,id text NOT NULL,created_by text NOT NULL,idempotency_key text NOT NULL,request_digest text NOT NULL,status text NOT NULL,body jsonb NOT NULL,PRIMARY KEY(workspace_id,id),UNIQUE(workspace_id,created_by,idempotency_key));
 CREATE TABLE IF NOT EXISTS automation_node_assignments(workspace_id text NOT NULL,owner_id text NOT NULL,command_key text NOT NULL,digest text NOT NULL,body jsonb NOT NULL,PRIMARY KEY(workspace_id,owner_id,command_key));
 CREATE INDEX IF NOT EXISTS cowork_dag_runs_pending ON cowork_dag_runs(status) WHERE status IN ('queued','running','canceling');
 CREATE TABLE IF NOT EXISTS agent_flow_tokens(id text PRIMARY KEY,workspace_id text NOT NULL,definition_id text NOT NULL DEFAULT '',name text NOT NULL,scopes text[] NOT NULL,secret_hash bytea NOT NULL,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL,last_used_at timestamptz,revoked_at timestamptz,revoked_by text NOT NULL DEFAULT '');
 CREATE INDEX IF NOT EXISTS agent_flow_tokens_scope ON agent_flow_tokens(workspace_id,definition_id) WHERE revoked_at IS NULL;
 `+messagePlanSchema+waitsSchema+externalWaitsSchema+trialSchema+runListIndexes+journalSchema+toolTraceSchema+concurrencySchema+flowMemorySchema+conversionArchiveSchema+flowRestoreReceiptSchema)
	if err != nil {
		return err
	}
	if err = s.migrateEvents(ctx); err != nil {
		return err
	}
	if err = openapikey.Migrate(ctx, s.Pool); err != nil {
		return err
	}
	return (recovery.PostgresStore{Pool: s.Pool}).Migrate(ctx)
}
func readJSON[T any](row pgx.Row) (T, error) {
	var result T
	var raw []byte
	err := row.Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrNotFound
	}
	if err != nil {
		return result, err
	}
	err = json.Unmarshal(raw, &result)
	return result, err
}
func listJSON[T any](rows pgx.Rows) ([]T, error) {
	defer rows.Close()
	result := []T{}
	for rows.Next() {
		item, err := readJSON[T](rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
func (s PostgresStore) ListDefinitions(ctx context.Context, workspace string) ([]automation.Definition, error) {
	rows, err := s.Pool.Query(ctx, `SELECT body FROM cowork_dag_definitions WHERE workspace_id=$1 AND deleted_at IS NULL ORDER BY id`, workspace)
	if err != nil {
		return nil, err
	}
	return listJSON[automation.Definition](rows)
}
func (s PostgresStore) GetDefinition(ctx context.Context, workspace, id string) (automation.Definition, error) {
	return readJSON[automation.Definition](s.Pool.QueryRow(ctx, `SELECT body FROM cowork_dag_definitions WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL`, workspace, id))
}

func (s PostgresStore) LatestSuccessfulRun(ctx context.Context, workspace, definition string) (automation.Run, error) {
	return latestSuccessfulRun(ctx, s.Pool, workspace, definition)
}

func latestSuccessfulRun(ctx context.Context, q rowQuerier, workspace, definition string) (automation.Run, error) {
	return readJSON[automation.Run](q.QueryRow(ctx, `SELECT body FROM cowork_dag_runs
 WHERE workspace_id=$1 AND status='succeeded' AND body->>'definitionId'=$2
 AND NOT COALESCE((body->>'trial')::boolean,false)
 ORDER BY (body->>'createdAt')::timestamptz DESC,id DESC LIMIT 1`, workspace, definition))
}

func (s PostgresStore) SaveDefinition(ctx context.Context, def automation.Definition, expected uint64) (automation.Definition, error) {
	if def.AuthoringVersion == automation.ManagedAgentAuthoring {
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			return automation.Definition{}, err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err = lockManagedAgentReferences(ctx, tx, def); err != nil {
			return automation.Definition{}, err
		}
		if err = saveCurrentBody(ctx, tx, def, expected); err != nil {
			return automation.Definition{}, err
		}
		return def, tx.Commit(ctx)
	}
	raw, err := json.Marshal(def)
	if err != nil {
		return automation.Definition{}, err
	}
	if expected == 0 {
		tag, err := s.Pool.Exec(ctx, `INSERT INTO cowork_dag_definitions(workspace_id,id,revision,body) VALUES($1,$2,1,$3) ON CONFLICT DO NOTHING`, def.WorkspaceID, def.ID, raw)
		if err != nil {
			return automation.Definition{}, err
		}
		if tag.RowsAffected() != 1 {
			return automation.Definition{}, ErrConflict
		}
	} else {
		tag, err := s.Pool.Exec(ctx, `UPDATE cowork_dag_definitions SET revision=$3,body=$4 WHERE workspace_id=$1 AND id=$2 AND revision=$5 AND deleted_at IS NULL`, def.WorkspaceID, def.ID, def.Revision, raw, expected)
		if err != nil {
			return automation.Definition{}, err
		}
		if tag.RowsAffected() != 1 {
			return automation.Definition{}, ErrConflict
		}
	}
	return def, nil
}
func (s PostgresStore) Publish(ctx context.Context, revision automation.Revision) (automation.Revision, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return automation.Revision{}, err
	}
	defer tx.Rollback(ctx)
	var current uint64
	def := revision.Definition
	if err = lockManagedAgentReferences(ctx, tx, def); err != nil {
		return automation.Revision{}, err
	}
	// 同一 Workspace 的发布串行校验命令，历史 revision 保留原命令，不另建路由目录。
	err = tx.QueryRow(ctx, `SELECT revision FROM cowork_dag_definitions WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, def.WorkspaceID, def.ID).Scan(&current)
	if err != nil {
		return automation.Revision{}, err
	}
	if current != def.Revision {
		return automation.Revision{}, ErrConflict
	}
	if err = checkConversionLocked(ctx, tx, def); err != nil {
		return automation.Revision{}, err
	}
	raw, err := json.Marshal(revision)
	if err != nil {
		return automation.Revision{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cowork_dag_revisions(workspace_id,definition_id,revision,digest,body) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, def.WorkspaceID, def.ID, def.Revision, revision.Digest, raw)
	if err != nil {
		return automation.Revision{}, err
	}
	stored, err := readJSON[automation.Revision](tx.QueryRow(ctx, `SELECT body FROM cowork_dag_revisions WHERE workspace_id=$1 AND definition_id=$2 AND revision=$3`, def.WorkspaceID, def.ID, def.Revision))
	if err != nil {
		return automation.Revision{}, err
	}
	if stored.Digest != revision.Digest {
		return automation.Revision{}, ErrConflict
	}
	if err = tx.Commit(ctx); err != nil {
		return automation.Revision{}, err
	}
	return stored, nil
}
func (s PostgresStore) GetRevision(ctx context.Context, workspace, id string, version uint64) (automation.Revision, error) {
	return readJSON[automation.Revision](s.Pool.QueryRow(ctx, `SELECT body FROM cowork_dag_revisions WHERE workspace_id=$1 AND definition_id=$2 AND revision=$3`, workspace, id, version))
}
func (s PostgresStore) LatestRevision(ctx context.Context, workspace, id string) (automation.Revision, error) {
	return readJSON[automation.Revision](s.Pool.QueryRow(ctx, `SELECT body FROM cowork_dag_revisions WHERE workspace_id=$1 AND definition_id=$2 ORDER BY revision DESC LIMIT 1`, workspace, id))
}

// FlowSchedule 是一个需要 CronJob 的编排：未删除，最新发布版本的触发方式是 schedule。
type FlowSchedule struct {
	WorkspaceID  string
	DefinitionID string
	// Revision 是最新发布的版本号，CronJob 用它作为代次。
	Revision uint64
	Cron     string
	// Timezone 为空表示 UTC。
	Timezone string
	Paused   bool
}

// ListFlowSchedules 列出全部工作区中需要 CronJob 的编排。暂停的编排也列出，CronJob 保留但暂停。
func (s PostgresStore) ListFlowSchedules(ctx context.Context) ([]FlowSchedule, error) {
	rows, err := s.Pool.Query(ctx, `SELECT d.workspace_id,d.id,r.revision,r.body#>>'{definition,trigger,cron}',COALESCE(r.body#>>'{definition,trigger,timezone}',''),d.paused
 FROM cowork_dag_definitions d CROSS JOIN LATERAL (SELECT revision,body FROM cowork_dag_revisions WHERE workspace_id=d.workspace_id AND definition_id=d.id ORDER BY revision DESC LIMIT 1) r
 WHERE d.deleted_at IS NULL AND r.body#>>'{definition,trigger,kind}'='schedule' ORDER BY d.workspace_id,d.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[FlowSchedule])
}
func (s PostgresStore) CreateRun(ctx context.Context, run automation.Run, key, digest string) (automation.Run, error) {
	raw, err := json.Marshal(run)
	if err != nil {
		return automation.Run{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return automation.Run{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockRunManagedAgents(ctx, tx, run); err != nil {
		return automation.Run{}, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cowork_dag_runs(workspace_id,id,created_by,idempotency_key,request_digest,status,body,active_elapsed_ms,suspended_at,wait_expires_at,wait_revision) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT DO NOTHING`,
		run.WorkspaceID, run.ID, run.CreatedBy, key, digest, run.Status, raw, run.ActiveMillis, run.SuspendedAt, run.WaitExpiresAt, boundedWaitRevision(run.WaitRevision))
	if err != nil {
		return automation.Run{}, err
	}
	if tag.RowsAffected() == 1 {
		if err = insertRunCreatedEvent(ctx, tx, run); err != nil {
			return automation.Run{}, err
		}
	}
	var existing []byte
	var prior string
	err = tx.QueryRow(ctx, `SELECT body,request_digest FROM cowork_dag_runs WHERE workspace_id=$1 AND created_by=$2 AND idempotency_key=$3`, run.WorkspaceID, run.CreatedBy, key).Scan(&existing, &prior)
	if err != nil {
		return automation.Run{}, err
	}
	if prior != digest {
		return automation.Run{}, ErrConflict
	}
	if err = json.Unmarshal(existing, &run); err != nil {
		return automation.Run{}, err
	}
	return run, tx.Commit(ctx)
}

// insertRunCreatedEvent records cowork.run.created in the same transaction as
// the Run row. Its data carries the frozen Environment snapshots, so the
// admission decision stays auditable even after the Run body is pruned. It
// holds no Environment value.
func insertRunCreatedEvent(ctx context.Context, tx pgx.Tx, run automation.Run) error {
	data := map[string]any{"runId": run.ID, "definitionId": run.DefinitionID, "revision": run.Revision, "digest": run.Digest}
	if run.Environment != nil {
		data["environment"] = run.Environment
	}
	if len(run.Environments) > 0 {
		data["environments"] = run.Environments
	}
	markTrial(data, run)
	e := automation.Event{ID: run.ID + ":created", WorkspaceID: run.WorkspaceID, Source: "cowork", Type: "cowork.run.created", Subject: run.DefinitionID, OccurredAt: run.CreatedAt, ReceivedAt: run.CreatedAt, CorrelationID: run.CorrelationID, CausationID: run.EventID, Depth: run.EventDepth + 1, Data: data}
	if e.CorrelationID == "" {
		e.CorrelationID = run.ID
	}
	return insertEvent(ctx, tx, e)
}

func insertEvent(ctx context.Context, tx pgx.Tx, e automation.Event) error {
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cowork_events(workspace_id,source,id,digest,body) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, e.WorkspaceID, e.Source, e.ID, hashValue(e), body)
	return err
}

func (s PostgresStore) GetRun(ctx context.Context, workspace, id string) (automation.Run, error) {
	value, err := readJSON[automation.Run](s.Pool.QueryRow(ctx, `SELECT body FROM cowork_dag_runs WHERE workspace_id=$1 AND id=$2`, workspace, id))
	if err == nil {
		value.ExecutionGeneration = runGeneration(value)
	}
	return value, err
}

// RequestCancellation changes only the intent, preserving the latest node snapshot.
// A waiting Run is canceled too; its open waits close in the same transaction.
// Repeated requests and requests after completion are idempotent.
func (s PostgresStore) RequestCancellation(ctx context.Context, workspace, id string, at time.Time) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	canceled, err := cancelRun(ctx, tx, workspace, id, at, "")
	if err != nil {
		return err
	}
	if canceled {
		return tx.Commit(ctx)
	}
	_, err = s.GetRun(ctx, workspace, id)
	return err
}

// UpdateRun ignores observations of an obsolete phase. In particular, a worker
// that read queued/running before cancellation cannot overwrite canceling.
// It also ignores an observation from an older writer of the same execution
// generation: its writerEpoch is lower than the stored one.
func (s PostgresStore) UpdateRun(ctx context.Context, run automation.Run, expectedStatus string, expectedGeneration uint64) error {
	if runGeneration(run) != expectedGeneration {
		return ErrConflict
	}
	return s.updateRun(ctx, run, expectedStatus, expectedGeneration, false, nil)
}

// ApplyRecovery 仅允许已接受恢复意图推进一个代次，旧观察与重复回执不能覆盖新代次。
func (s PostgresStore) ApplyRecovery(ctx context.Context, run automation.Run, expectedGeneration uint64) error {
	if runGeneration(run) != expectedGeneration+1 {
		return ErrConflict
	}
	return s.updateRun(ctx, run, "", expectedGeneration, true, nil)
}

func (s PostgresStore) updateRun(ctx context.Context, run automation.Run, expectedStatus string, expectedGeneration uint64, recovering bool, journal *automation.RunJournal) error {
	raw, err := json.Marshal(run)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE cowork_dag_runs SET status=$3,body=$4,active_elapsed_ms=$10,suspended_at=$11,wait_expires_at=$12,wait_revision=$13 WHERE workspace_id=$1 AND id=$2 AND COALESCE(NULLIF((body->>'executionGeneration')::bigint,0),1)=$6 AND (($7 AND status IN ('failed','canceled','waiting')) OR (NOT $7 AND status IN ('queued','running','canceling') AND status=$5 AND COALESCE((body->>'sequence')::bigint,0)<=$8 AND COALESCE((body->>'writerEpoch')::bigint,0)<=$9))`,
		run.WorkspaceID, run.ID, run.Status, raw, expectedStatus, expectedGeneration, recovering, run.Sequence, run.WriterEpoch, run.ActiveMillis, run.SuspendedAt, run.WaitExpiresAt, boundedWaitRevision(run.WaitRevision))
	if err != nil {
		return err
	}
	if recovering && tag.RowsAffected() == 0 {
		current, readErr := s.GetRun(ctx, run.WorkspaceID, run.ID)
		if readErr != nil {
			return readErr
		}
		if runGeneration(current) != runGeneration(run) {
			return ErrConflict
		}
	}
	if tag.RowsAffected() == 1 {
		if err = observeRun(ctx, tx, run, journal); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// observeRun 在投影更新的事务中保存 journal（有时）、处理等待项，并为终态写入 Run 事件。
func observeRun(ctx context.Context, tx pgx.Tx, run automation.Run, journal *automation.RunJournal) error {
	if err := observeJournal(ctx, tx, journal); err != nil {
		return err
	}
	if err := observeWaits(ctx, tx, run); err != nil {
		return err
	}
	if !terminalRunStatus(run.Status) {
		return nil
	}
	if err := enqueueFlowMemory(ctx, tx, run); err != nil {
		return err
	}
	outputs := map[string]any{}
	for _, n := range run.Nodes {
		if n.Status == "succeeded" {
			outputs[n.ID] = n.Output
		}
	}
	e := automation.Event{ID: runEventID(run, run.Status), WorkspaceID: run.WorkspaceID, Source: "cowork", Type: "cowork.run." + run.Status, Subject: run.DefinitionID, OccurredAt: run.UpdatedAt, ReceivedAt: run.UpdatedAt, CorrelationID: run.CorrelationID, CausationID: run.EventID, Depth: run.EventDepth + 1, Data: map[string]any{"runId": run.ID, "definitionId": run.DefinitionID, "definitionName": run.DefinitionName, "revision": run.Revision, "status": run.Status, "executionGeneration": runGeneration(run), "outputs": outputs}}
	if e.CorrelationID == "" {
		e.CorrelationID = run.ID
	}
	e.Data["notifications"], e.Data["createdBy"] = run.Notifications, run.RunAs
	markTrial(e.Data, run)
	addDelivery(e.Data, run)
	return insertEvent(ctx, tx, e)
}
func boundedWaitRevision(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func (s PostgresStore) PendingRuns(ctx context.Context) ([]automation.Run, error) {
	rows, err := s.Pool.Query(ctx, `SELECT body FROM cowork_dag_runs WHERE status IN ('queued','running','canceling')
 ORDER BY body->>'updatedAt' LIMIT 100`)
	if err != nil {
		return nil, err
	}
	return listJSON[automation.Run](rows)
}
